package layout

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// DirectWireRoute represents a signal net kept as clean orthogonal direct wires
// (instead of decoupled net ports) under minimal-labels or hybrid-threshold
// templates.
type DirectWireRoute struct {
	Net          string      `json:"net"`
	Zone         string      `json:"zone"`
	Pins         []string    `json:"pins"`
	Polylines    [][]float64 `json:"polylines"`
	Span         float64     `json:"span"`
	PreservedBus bool        `json:"preservedBus,omitempty"`
}

type absPinNode struct {
	ref      string // "U1:3"
	desig    string
	pinNum   string
	zone     string
	x, y     float64
	outX     float64
	outY     float64
	dir      string
	groupIdx int
	zoneIdx  int
	termIdx  int
}

type routedSeg struct {
	net            string
	x1, y1, x2, y2 float64
}

// synthesizeDirectWires converts eligible decoupled signal nets back into clean
// obstacle-avoiding orthogonal direct wires according to the template's
// WiringPolicy. Fail-closed: if a net cannot be routed without crossing a
// component/stub obstacle or overlapping a foreign net's track, it stays
// decoupled as clean netports.
func synthesizeDirectWires(out *zoneArrangeOut, execs []MemberExec, tpl LayoutTemplate) ([]DirectWireRoute, map[string]bool) {
	suppressed := map[string]bool{}
	if out == nil || out.Verdict != "pass" || tpl.WiringPolicy == "decouple-all" || len(out.Decoupled) == 0 {
		return nil, suppressed
	}

	rectByZone := map[string]layoutBBox{}
	for _, p := range out.Arrange.Placed {
		rectByZone[p.Name] = p.Rect
	}

	// Build absolute component bodies + power/ground stub keepouts as obstacles.
	var obstacles []layoutBBox
	pinByRef := map[string]absPinNode{}
	execByDesig := map[string]MemberExec{}
	for _, e := range execs {
		execByDesig[strings.ToUpper(e.Designator)] = e
	}

	for zi, z := range out.Zones {
		rect, ok := rectByZone[z.Name]
		if !ok {
			continue
		}
		offX := rect.MinX + z.ContentOrigin[0] - z.Content.MinX
		offY := rect.MinY + z.ContentOrigin[1] - z.Content.MinY
		for gi, g := range z.Groups {
			body := layoutBBox{
				MinX: g.Body.MinX + offX, MinY: g.Body.MinY + offY,
				MaxX: g.Body.MaxX + offX, MaxY: g.Body.MaxY + offY,
			}
			obstacles = append(obstacles, body)
			desUpper := strings.ToUpper(g.Designator)
			me, hasExec := execByDesig[desUpper]
			for ti, t := range g.Terms {
				px := snap5(t.PinX + offX)
				py := snap5(t.PinY + offY)
				// Power/ground flags stay as real symbols; reserve their stub space as obstacle
				if classifyNetRole(t.Net) != "signal" {
					stub := t.Offset
					if stub <= 0 {
						stub = 20
					}
					sx, sy := px, py
					switch t.Dir {
					case "left":
						sx -= stub + 12
					case "right":
						sx += stub + 12
					case "up":
						sy += stub + 12
					case "down":
						sy -= stub + 12
					}
					obstacles = append(obstacles, layoutBBox{
						MinX: minF(px, sx) - 4, MinY: minF(py, sy) - 4,
						MaxX: maxF(px, sx) + 4, MaxY: maxF(py, sy) + 4,
					})
				}

				pinNum := ""
				if hasExec && ti < len(me.Terms) && me.Terms[ti].Net == t.Net {
					pinNum = me.Terms[ti].Pin
				} else if hasExec {
					for _, et := range me.Terms {
						if et.Net == t.Net && et.Dir == t.Dir {
							pinNum = et.Pin
							break
						}
					}
				}
				if pinNum == "" {
					continue
				}
				stub := 15.0
				ox, oy := px, py
				switch t.Dir {
				case "left":
					ox = snap5(px - stub)
				case "right":
					ox = snap5(px + stub)
				case "up":
					oy = snap5(py + stub)
				case "down":
					oy = snap5(py - stub)
				default:
					ox = snap5(px + stub)
				}
				ref := fmt.Sprintf("%s:%s", desUpper, pinNum)
				pinByRef[ref] = absPinNode{
					ref: ref, desig: desUpper, pinNum: pinNum, zone: z.Name,
					x: px, y: py, outX: ox, outY: oy, dir: t.Dir,
					zoneIdx: zi, groupIdx: gi, termIdx: ti,
				}
			}
		}
	}

	var routes []DirectWireRoute
	var routedSegs []routedSeg
	laneIdx := 0

	for _, dec := range out.Decoupled {
		if classifyNetRole(dec.Net) != "signal" {
			continue
		}
		if tpl.MaxDirectWirePins > 0 && len(dec.Pins) > tpl.MaxDirectWirePins {
			continue
		}
		var nodes []absPinNode
		zonesSeen := map[string]bool{}
		allFound := true
		for _, ref := range dec.Pins {
			n, ok := pinByRef[strings.ToUpper(ref)]
			if !ok {
				allFound = false
				break
			}
			nodes = append(nodes, n)
			zonesSeen[n.zone] = true
		}
		if !allFound || len(nodes) < 2 || len(zonesSeen) > 1 {
			continue
		}
		minX, minY := nodes[0].x, nodes[0].y
		maxX, maxY := minX, minY
		for _, n := range nodes[1:] {
			minX, maxX = minF(minX, n.x), maxF(maxX, n.x)
			minY, maxY = minF(minY, n.y), maxF(maxY, n.y)
		}
		span := (maxX - minX) + (maxY - minY)
		if tpl.MaxDirectWireSpan > 0 && span > tpl.MaxDirectWireSpan {
			continue
		}

		// Connect pins with deterministic Manhattan MST using verified collision-free orthogonal channels.
		sort.Slice(nodes, func(i, j int) bool { return nodes[i].ref < nodes[j].ref })
		inTree := make([]bool, len(nodes))
		inTree[0] = true
		var polys [][]float64
		var netSegs []routedSeg
		allRouted := true
		for step := 1; step < len(nodes); step++ {
			bestA, bestB := -1, -1
			bestD := math.MaxFloat64
			for i := range nodes {
				if !inTree[i] {
					continue
				}
				for j := range nodes {
					if inTree[j] {
						continue
					}
					d := math.Abs(nodes[i].outX-nodes[j].outX) + math.Abs(nodes[i].outY-nodes[j].outY)
					if d < bestD {
						bestD, bestA, bestB = d, i, j
					}
				}
			}
			if bestA < 0 || bestB < 0 {
				allRouted = false
				break
			}
			inTree[bestB] = true
			poly, ok := routeOrthogonalPair(dec.Net, nodes[bestA], nodes[bestB], obstacles, routedSegs, laneIdx)
			if !ok {
				allRouted = false
				break
			}
			laneIdx++
			polys = append(polys, poly)
			for k := 0; k+3 < len(poly); k += 2 {
				netSegs = append(netSegs, routedSeg{net: dec.Net, x1: poly[k], y1: poly[k+1], x2: poly[k+2], y2: poly[k+3]})
			}
		}

		if !allRouted || len(polys) == 0 {
			// Fail-closed: keep this net as clean decoupled netports instead of drawing a messy/colliding wire.
			continue
		}
		routedSegs = append(routedSegs, netSegs...)
		pinLabels := make([]string, len(nodes))
		for i, n := range nodes {
			pinLabels[i] = n.ref
			suppressed[n.ref] = true
		}
		routes = append(routes, DirectWireRoute{
			Net:       dec.Net,
			Zone:      nodes[0].zone,
			Pins:      pinLabels,
			Polylines: polys,
			Span:      math.Round(span),
		})
	}
	return routes, suppressed
}

// preserveRigidArrayBuses keeps internal bus wires intact (translated rigidly by
// each retained auto_array_* zone's uniform (dx, dy)) instead of shattering dense
// LED/switch matrices into hundreds of overlapping per-part netports.
func preserveRigidArrayBuses(out *zoneArrangeOut, comps []layoutComp, wires []schGroupWire, execs []MemberExec) ([]DirectWireRoute, map[string]bool) {
	suppressed := map[string]bool{}
	if out == nil || out.Verdict != "pass" || len(wires) == 0 {
		return nil, suppressed
	}
	execByDesig := map[string]MemberExec{}
	for _, e := range execs {
		execByDesig[strings.ToUpper(e.Designator)] = e
	}

	type rigidZone struct {
		name    string
		dx, dy  float64
		members map[string]bool
	}
	var rigid []rigidZone
	for _, z := range out.Zones {
		if !z.Retained || !strings.HasPrefix(z.Name, "auto_array_") || len(z.Groups) < 16 {
			continue
		}
		members := make(map[string]bool, len(z.Groups))
		var dx, dy float64
		uniform := true
		for i, g := range z.Groups {
			d := strings.ToUpper(g.Designator)
			me, ok := execByDesig[d]
			if !ok || me.Rotate {
				uniform = false
				break
			}
			if i == 0 {
				dx, dy = me.DX, me.DY
			} else if math.Abs(me.DX-dx) > 1e-3 || math.Abs(me.DY-dy) > 1e-3 {
				uniform = false
				break
			}
			members[d] = true
		}
		if uniform && len(members) >= 16 {
			rigid = append(rigid, rigidZone{name: z.Name, dx: snap5(dx), dy: snap5(dy), members: members})
		}
	}
	if len(rigid) == 0 {
		return nil, suppressed
	}

	roots := tidyWireRoots(wires)
	attachIdx := newTidyAttachIndex(wires, roots, nil)

	// Map each wire root to its consistent named net and touching (desig, pin) set.
	rootNet := map[int]string{}
	rootConflict := map[int]bool{}
	wiresByRoot := map[int][]int{}
	for i, w := range wires {
		r := roots[i]
		wiresByRoot[r] = append(wiresByRoot[r], i)
		if n := strings.TrimSpace(w.Net); zaWireNetNamed(n) {
			if prev, exists := rootNet[r]; !exists {
				rootNet[r] = n
			} else if prev != n {
				rootConflict[r] = true
			}
		}
	}

	type pinRef struct {
		desig string
		pin   string
	}
	rootPins := map[int][]pinRef{}
	rootParts := map[int]map[string]bool{}
	for _, c := range comps {
		if c.ComponentType != "part" && c.ComponentType != "" {
			continue
		}
		d := strings.ToUpper(label(c))
		for _, p := range c.Pins {
			seenR := map[int]bool{}
			attachIdx.forEachTouchingWire(p.X, p.Y, func(wi int) {
				r := roots[wi]
				if seenR[r] {
					return
				}
				seenR[r] = true
				rootPins[r] = append(rootPins[r], pinRef{desig: d, pin: p.Number})
				if rootParts[r] == nil {
					rootParts[r] = map[string]bool{}
				}
				rootParts[r][d] = true
			})
		}
	}

	var routes []DirectWireRoute
	for _, rz := range rigid {
		var rIDs []int
		for r, parts := range rootParts {
			if len(parts) < 2 || rootConflict[r] || rootNet[r] == "" {
				continue
			}
			allIn := true
			for d := range parts {
				if !rz.members[d] {
					allIn = false
					break
				}
			}
			if allIn {
				rIDs = append(rIDs, r)
			}
		}
		sort.Ints(rIDs)
		for _, r := range rIDs {
			netName := rootNet[r]
			var polys [][]float64
			minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
			addSeg := func(x1, y1, x2, y2 float64) {
				tx1, ty1 := snap5(x1+rz.dx), snap5(y1+rz.dy)
				tx2, ty2 := snap5(x2+rz.dx), snap5(y2+rz.dy)
				if tx1 == tx2 && ty1 == ty2 {
					return
				}
				polys = append(polys, []float64{tx1, ty1, tx2, ty2})
				minX = minF(minX, minF(tx1, tx2))
				maxX = maxF(maxX, maxF(tx1, tx2))
				minY = minF(minY, minF(ty1, ty2))
				maxY = maxF(maxY, maxF(ty1, ty2))
			}
			for _, wi := range wiresByRoot[r] {
				w := wires[wi]
				if len(w.ObservedSegments) > 0 {
					for _, s := range w.ObservedSegments {
						addSeg(s[0], s[1], s[2], s[3])
					}
				} else if len(w.Points) >= 4 {
					for k := 0; k+3 < len(w.Points); k += 2 {
						addSeg(w.Points[k], w.Points[k+1], w.Points[k+2], w.Points[k+3])
					}
				}
			}
			if len(polys) == 0 {
				continue
			}
			var pins []string
			for _, pr := range rootPins[r] {
				ref := fmt.Sprintf("%s:%s", pr.desig, pr.pin)
				suppressed[ref] = true
				pins = append(pins, ref)
			}
			sort.Strings(pins)
			routes = append(routes, DirectWireRoute{
				Net:          netName,
				Zone:         rz.name,
				Pins:         pins,
				Polylines:    polys,
				Span:         math.Round((maxX-minX)+(maxY-minY)),
				PreservedBus: true,
			})
		}
	}
	return routes, suppressed
}

func segHitsObstacles(x1, y1, x2, y2 float64, obs []layoutBBox, pad float64) bool {
	minX, maxX := minF(x1, x2), maxF(x1, x2)
	minY, maxY := minF(y1, y2), maxF(y1, y2)
	for _, b := range obs {
		if maxX > b.MinX-pad && minX < b.MaxX+pad && maxY > b.MinY-pad && minY < b.MaxY+pad {
			return true
		}
	}
	return false
}

// segHitsForeignTrack rejects collinear overlap or close parallel sharing (< 8 units)
// with an already-routed foreign net segment, keeping parallel buses cleanly separated.
func segHitsForeignTrack(net string, x1, y1, x2, y2 float64, routed []routedSeg) bool {
	const clear = 8.0
	h := math.Abs(y1-y2) < 1e-6
	v := math.Abs(x1-x2) < 1e-6
	minX, maxX := minF(x1, x2), maxF(x1, x2)
	minY, maxY := minF(y1, y2), maxF(y1, y2)
	for _, s := range routed {
		if s.net == net {
			continue
		}
		sh := math.Abs(s.y1-s.y2) < 1e-6
		sv := math.Abs(s.x1-s.x2) < 1e-6
		sMinX, sMaxX := minF(s.x1, s.x2), maxF(s.x1, s.x2)
		sMinY, sMaxY := minF(s.y1, s.y2), maxF(s.y1, s.y2)
		if h && sh && math.Abs(y1-s.y1) < clear && maxX >= sMinX-clear && minX <= sMaxX+clear {
			return true
		}
		if v && sv && math.Abs(x1-s.x1) < clear && maxY >= sMinY-clear && minY <= sMaxY+clear {
			return true
		}
	}
	return false
}

func compactPolyline(pts [][2]float64) []float64 {
	var clean [][2]float64
	for _, p := range pts {
		if len(clean) > 0 && clean[len(clean)-1] == p {
			continue
		}
		if len(clean) >= 2 {
			a, b := clean[len(clean)-2], clean[len(clean)-1]
			if (a[0] == b[0] && b[0] == p[0]) || (a[1] == b[1] && b[1] == p[1]) {
				clean[len(clean)-1] = p
				continue
			}
		}
		clean = append(clean, p)
	}
	out := make([]float64, 0, len(clean)*2)
	for _, p := range clean {
		out = append(out, p[0], p[1])
	}
	return out
}

// routeOrthogonalPair searches clean L/Z/bypass orthogonal channels between a and b,
// avoiding both component/flag obstacles and already-routed foreign net tracks.
func routeOrthogonalPair(net string, a, b absPinNode, obstacles []layoutBBox, routed []routedSeg, laneIdx int) ([]float64, bool) {
	const pad = 5.0
	midY := snap5((a.outY + b.outY) / 2)
	midX := snap5((a.outX + b.outX) / 2)
	maxY := maxF(a.outY, b.outY)
	minY := minF(a.outY, b.outY)
	maxX := maxF(a.outX, b.outX)
	minX := minF(a.outX, b.outX)

	candidates := [][][2]float64{
		{{a.x, a.y}, {a.outX, a.outY}, {b.outX, a.outY}, {b.outX, b.outY}, {b.x, b.y}},
		{{a.x, a.y}, {a.outX, a.outY}, {a.outX, b.outY}, {b.outX, b.outY}, {b.x, b.y}},
	}
	// Midpoint Z-channels with clean 10-unit lane offsets
	for _, shift := range []float64{0, 10, -10, 20, -20, 30, -30} {
		candidates = append(candidates,
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {a.outX, snap5(midY + shift)}, {b.outX, snap5(midY + shift)}, {b.outX, b.outY}, {b.x, b.y}},
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {snap5(midX + shift), a.outY}, {snap5(midX + shift), b.outY}, {b.outX, b.outY}, {b.x, b.y}},
		)
	}
	// Outer bypass channels above/below/left/right
	laneBump := float64(laneIdx%4) * 10.0
	for _, off := range []float64{15, 25, 40, 60, 85, 115} {
		yUp := snap5(maxY + off + laneBump)
		yDn := snap5(minY - off - laneBump)
		xRt := snap5(maxX + off + laneBump)
		xLt := snap5(minX - off - laneBump)
		candidates = append(candidates,
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {a.outX, yUp}, {b.outX, yUp}, {b.outX, b.outY}, {b.x, b.y}},
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {a.outX, yDn}, {b.outX, yDn}, {b.outX, b.outY}, {b.x, b.y}},
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {xRt, a.outY}, {xRt, b.outY}, {b.outX, b.outY}, {b.x, b.y}},
			[][2]float64{{a.x, a.y}, {a.outX, a.outY}, {xLt, a.outY}, {xLt, b.outY}, {b.outX, b.outY}, {b.x, b.y}},
		)
	}

	for _, cand := range candidates {
		poly := compactPolyline(cand)
		if len(poly) < 4 {
			continue
		}
		bad := false
		segCount := (len(poly) - 2) / 2
		for i := 0; i < segCount; i++ {
			x1, y1, x2, y2 := poly[2*i], poly[2*i+1], poly[2*i+2], poly[2*i+3]
			segLen := math.Abs(x2-x1) + math.Abs(y2-y1)
			isOwnPinStub := (i == 0 || i == segCount-1) && segLen <= 20.5
			if !isOwnPinStub && segHitsObstacles(x1, y1, x2, y2, obstacles, pad) {
				bad = true
				break
			}
			if segHitsForeignTrack(net, x1, y1, x2, y2, routed) {
				bad = true
				break
			}
		}
		if !bad {
			return poly, true
		}
	}
	return nil, false
}
