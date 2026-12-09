package layout

import (
	"fmt"
	"html"
	"math"
	"strings"
)

var zonePalette = []struct {
	fill   string
	stroke string
	label  string
}{
	{"#EFF6FF", "#2563EB", "#1D4ED8"},
	{"#F0FDF4", "#16A34A", "#15803D"},
	{"#FEF3C7", "#D97706", "#B45309"},
	{"#FDF2F8", "#DB2777", "#BE185D"},
	{"#F5F3FF", "#7C3AED", "#6D28D9"},
	{"#ECFEFF", "#0891B2", "#0E7490"},
}

func svgY(sheet layoutBBox, y float64) float64 {
	return sheet.MaxY - (y - sheet.MinY)
}

func svgRect(sheet layoutBBox, b layoutBBox) (x, y, w, h float64) {
	x = b.MinX - sheet.MinX
	w = b.MaxX - b.MinX
	h = b.MaxY - b.MinY
	y = sheet.MaxY - b.MaxY
	return x, y, w, h
}

func classifyNetRole(net string) string {
	u := strings.ToUpper(strings.TrimSpace(net))
	if u == "" {
		return "signal"
	}
	if u == "GND" || u == "AGND" || u == "DGND" || u == "PGND" || u == "VSS" || strings.HasPrefix(u, "GND_") || strings.HasSuffix(u, "_GND") {
		return "ground"
	}
	if strings.HasPrefix(u, "+") || strings.HasPrefix(u, "VCC") || strings.HasPrefix(u, "VDD") || strings.HasPrefix(u, "VBUS") || strings.HasPrefix(u, "VIN") || u == "3V3" || u == "5V" {
		return "power"
	}
	return "signal"
}

func netStrokeColor(net string) string {
	switch classifyNetRole(net) {
	case "power":
		return "#DC2626"
	case "ground":
		return "#1D4ED8"
	default:
		return "#0F766E"
	}
}

func renderSheetChrome(sb *strings.Builder, sheet layoutBBox, keepout *layoutBBox, title string) {
	w := sheet.MaxX - sheet.MinX
	h := sheet.MaxY - sheet.MinY
	fmt.Fprintf(sb, `<rect x="0" y="0" width="%.1f" height="%.1f" fill="#FFFFFF" stroke="#94A3B8" stroke-width="2"/>`, w, h)
	fmt.Fprintf(sb, `<text x="14" y="22" font-family="ui-monospace,SFMono-Regular,Menlo,monospace" font-size="14" font-weight="700" fill="#0F172A">%s</text>`, html.EscapeString(title))
	if keepout != nil {
		kx, ky, kw, kh := svgRect(sheet, *keepout)
		fmt.Fprintf(sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="#F1F5F9" stroke="#94A3B8" stroke-dasharray="6,4" stroke-width="1.2"/>`, kx, ky, kw, kh)
		fmt.Fprintf(sb, `<text x="%.1f" y="%.1f" font-family="ui-sans-serif,system-ui,sans-serif" font-size="11" fill="#64748B">Title Block (Keepout)</text>`, kx+10, ky+18)
	}
}

func renderTerminalSymbol(sb *strings.Builder, ax, ay float64, dir, kind, net string) {
	role := classifyNetRole(net)
	if kind == "ground" {
		role = "ground"
	} else if kind == "power" {
		role = "power"
	}
	col := netStrokeColor(net)
	netAttr := html.EscapeString(net)

	switch role {
	case "ground":
		if dir == "down" || dir == "" {
			fmt.Fprintf(sb, `<g class="net-item" data-net="%s" stroke="%s" stroke-width="1.6" stroke-linecap="round">`, netAttr, col)
			fmt.Fprintf(sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, ax-7, ay, ax+7, ay)
			fmt.Fprintf(sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, ax-4.5, ay+3.5, ax+4.5, ay+3.5)
			fmt.Fprintf(sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, ax-2, ay+7, ax+2, ay+7)
			fmt.Fprintf(sb, `<text x="%.1f" y="%.1f" text-anchor="middle" stroke="none" fill="%s" font-family="ui-monospace,monospace" font-size="8" font-weight="600">%s</text>`, ax, ay+16, col, netAttr)
			sb.WriteString(`</g>`)
			return
		}
	case "power":
		if dir == "up" {
			fmt.Fprintf(sb, `<g class="net-item" data-net="%s" stroke="%s" stroke-width="1.8" stroke-linecap="round">`, netAttr, col)
			fmt.Fprintf(sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f"/>`, ax-7, ay, ax+7, ay)
			fmt.Fprintf(sb, `<text x="%.1f" y="%.1f" text-anchor="middle" stroke="none" fill="%s" font-family="ui-monospace,monospace" font-size="8.5" font-weight="700">%s</text>`, ax, ay-4, col, netAttr)
			sb.WriteString(`</g>`)
			return
		}
	}

	anchor := "start"
	tx, ty := ax+10, ay+3
	var poly string
	switch dir {
	case "left":
		anchor = "end"
		tx, ty = ax-10, ay+3
		poly = fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f", ax, ay, ax-4, ay-3.5, ax-8, ay-3.5, ax-8, ay+3.5, ax-4, ay+3.5)
	case "up":
		anchor = "middle"
		tx, ty = ax, ay-10
		poly = fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f", ax, ay, ax-3.5, ay-4, ax-3.5, ay-8, ax+3.5, ay-8, ax+3.5, ay-4)
	case "down":
		anchor = "middle"
		tx, ty = ax, ay+16
		poly = fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f", ax, ay, ax-3.5, ay+4, ax-3.5, ay+8, ax+3.5, ay+8, ax+3.5, ay+4)
	default:
		poly = fmt.Sprintf("%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f", ax, ay, ax+4, ay-3.5, ax+8, ay-3.5, ax+8, ay+3.5, ax+4, ay+3.5)
	}
	fmt.Fprintf(sb, `<g class="net-item" data-net="%s">`, netAttr)
	fmt.Fprintf(sb, `<polygon points="%s" fill="#FFFFFF" stroke="%s" stroke-width="1.3"/>`, poly, col)
	if net != "" {
		fmt.Fprintf(sb, `<text x="%.1f" y="%.1f" text-anchor="%s" font-family="ui-monospace,monospace" font-size="8.5" font-weight="600" fill="%s">%s</text>`,
			tx, ty, anchor, col, netAttr)
	}
	sb.WriteString(`</g>`)
}

// RenderBeforeSVG renders the original messy schematic scene before layout.
func RenderBeforeSVG(comps []layoutComp, wires []schGroupWire, out *zoneArrangeOut) string {
	sheet := out.Sheet
	w := sheet.MaxX - sheet.MinX
	h := sheet.MaxY - sheet.MinY
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-20 -20 %.1f %.1f" width="100%%" height="100%%">`, w+40, h+40)
	sb.WriteString(`<g id="before">`)
	renderSheetChrome(&sb, sheet, out.Keepout, "BEFORE — Original Schematic")

	for idx, z := range out.Zones {
		pal := zonePalette[idx%len(zonePalette)]
		rx, ry, rw, rh := svgRect(sheet, z.Current)
		fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="4" fill="%s" fill-opacity="0.22" stroke="%s" stroke-dasharray="5,4" stroke-width="1.2"/>`,
			rx, ry, rw, rh, pal.fill, pal.stroke)
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-monospace,monospace" font-size="10" fill="%s">%s</text>`,
			rx+4, ry+12, pal.label, html.EscapeString(z.Name))
	}

	for _, wire := range wires {
		if len(wire.Points) < 4 {
			continue
		}
		var pts []string
		for i := 0; i+1 < len(wire.Points); i += 2 {
			px := wire.Points[i] - sheet.MinX
			py := svgY(sheet, wire.Points[i+1])
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", px, py))
		}
		col := "#16A34A"
		if wire.Net != "" {
			col = netStrokeColor(wire.Net)
		}
		fmt.Fprintf(&sb, `<polyline class="net-item" data-net="%s" points="%s" fill="none" stroke="%s" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" opacity="0.82"/>`,
			html.EscapeString(wire.Net), strings.Join(pts, " "), col)
	}

	for _, c := range comps {
		if c.BBox == nil || c.ComponentType == "sheet" {
			continue
		}
		rx, ry, rw, rh := svgRect(sheet, *c.BBox)
		if isSchMarker(c.ComponentType) {
			col := netStrokeColor(c.Net)
			fmt.Fprintf(&sb, `<g class="net-item" data-net="%s">`, html.EscapeString(c.Net))
			fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2" fill="#FEF9C3" stroke="%s" stroke-width="1"/>`, rx, ry, rw, rh, col)
			if c.Net != "" {
				fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-monospace,monospace" font-size="8" fill="%s">%s</text>`, rx+2, ry+rh-2, col, html.EscapeString(c.Net))
			}
			sb.WriteString(`</g>`)
			continue
		}
		fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2" fill="#FFFBEB" stroke="#7F1D1D" stroke-width="1.5"/>`, rx, ry, rw, rh)
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-monospace,monospace" font-size="10" font-weight="700" fill="#0F172A">%s</text>`, rx+3, ry+12, html.EscapeString(label(c)))
		for _, p := range c.Pins {
			px := p.X - sheet.MinX
			py := svgY(sheet, p.Y)
			fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="2.1" fill="#DC2626"/>`, px, py)
		}
	}

	sb.WriteString(`</g></svg>`)
	return sb.String()
}

// RenderAfterSVG renders the default styled after SVG.
func RenderAfterSVG(out *zoneArrangeOut) string {
	tpl, _ := LookupTemplate("modular-decoupled")
	return RenderAfterSVGStyled(out, tpl, nil, nil, nil)
}

// RenderAfterSVGStyled renders the AFTER schematic honoring the template's
// frame style and synthesized direct orthogonal wires.
func RenderAfterSVGStyled(out *zoneArrangeOut, tpl LayoutTemplate, directRoutes []DirectWireRoute, suppressedPins map[string]bool, execs []MemberExec) string {
	sheet := out.Sheet
	w := sheet.MaxX - sheet.MinX
	h := sheet.MaxY - sheet.MinY
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-20 -20 %.1f %.1f" width="100%%" height="100%%">`, w+40, h+40)
	sb.WriteString(`<g id="after">`)
	title := fmt.Sprintf("AFTER — %s (%s, %d zones, %d direct)", tpl.ID, out.Verdict, len(out.Zones), len(directRoutes))
	renderSheetChrome(&sb, sheet, out.Keepout, title)

	rectByZone := map[string]zaPlaced{}
	for _, p := range out.Arrange.Placed {
		rectByZone[p.Name] = p
	}
	execByDesig := map[string]MemberExec{}
	for _, e := range execs {
		execByDesig[strings.ToUpper(e.Designator)] = e
	}

	// 1. Zone frames according to template.ZoneFrameStyle
	for idx, z := range out.Zones {
		pal := zonePalette[idx%len(zonePalette)]
		placed, ok := rectByZone[z.Name]
		if !ok {
			continue
		}
		rx, ry, rw, rh := svgRect(sheet, placed.Rect)
		header := z.Name
		if z.Core != "" {
			header = fmt.Sprintf("%s (core: %s)", z.Name, z.Core)
		}
		if placed.Edge == zaPinnedEdge {
			header += " [PINNED]"
		}
		switch tpl.ZoneFrameStyle {
		case "none":
			// Clean frameless sheet (only tiny muted section caption)
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-sans-serif,system-ui,sans-serif" font-size="10.5" font-weight="600" fill="#64748B">%s</text>`,
				rx+6, ry+14, html.EscapeString(header))
		case "subtle-tint":
			fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="8" fill="%s" fill-opacity="0.45" stroke="%s" stroke-opacity="0.35" stroke-dasharray="4,4" stroke-width="1"/>`,
				rx, ry, rw, rh, pal.fill, pal.stroke)
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-sans-serif,system-ui,sans-serif" font-size="10.5" font-weight="600" fill="%s">%s</text>`,
				rx+8, ry+14, pal.label, html.EscapeString(header))
		default: // labeled-box
			fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="6" fill="%s" stroke="%s" stroke-width="1.8"/>`,
				rx, ry, rw, rh, pal.fill, pal.stroke)
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-sans-serif,system-ui,sans-serif" font-size="11.5" font-weight="700" fill="%s">%s</text>`,
				rx+8, ry+15, pal.label, html.EscapeString(header))
		}
	}

	// 2. Direct orthogonal signal wires & rigidly preserved array buses
	for _, dr := range directRoutes {
		netAttr := html.EscapeString(dr.Net)
		stroke := "#15803D"
		strokeW := "2"
		if dr.PreservedBus {
			stroke = "#0D9488"
			strokeW = "1.25"
		}
		minX, maxY := math.Inf(1), math.Inf(-1)
		for _, poly := range dr.Polylines {
			if len(poly) < 4 {
				continue
			}
			var pts []string
			for i := 0; i+1 < len(poly); i += 2 {
				px := poly[i] - sheet.MinX
				py := svgY(sheet, poly[i+1])
				pts = append(pts, fmt.Sprintf("%.1f,%.1f", px, py))
				if poly[i] < minX {
					minX = poly[i]
				}
				if poly[i+1] > maxY {
					maxY = poly[i+1]
				}
			}
			fmt.Fprintf(&sb, `<polyline class="net-item" data-net="%s" points="%s" fill="none" stroke="%s" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round"/>`,
				netAttr, strings.Join(pts, " "), stroke, strokeW)
		}
		if dr.PreservedBus && len(dr.Polylines) > 0 && !math.IsInf(minX, 1) {
			// Place ONE compact bus label at the top-left boundary tip of the preserved matrix bus
			lx := minX - sheet.MinX + 2
			ly := svgY(sheet, maxY) - 2
			fmt.Fprintf(&sb, `<text class="net-item" data-net="%s" x="%.1f" y="%.1f" font-family="ui-monospace,monospace" font-size="6.8" font-weight="700" fill="#0F766E">%s</text>`,
				netAttr, lx, ly, netAttr)
		} else if len(dr.Polylines) > 0 && len(dr.Polylines[0]) >= 4 {
			// Place ONE clean inline wire label near the midpoint of the first direct route
			p := dr.Polylines[0]
			mid := (len(p) / 4) * 2
			mx := ((p[mid] + p[mid+2]) / 2) - sheet.MinX
			my := svgY(sheet, (p[mid+1]+p[mid+3])/2) - 4
			fmt.Fprintf(&sb, `<text class="net-item" data-net="%s" x="%.1f" y="%.1f" text-anchor="middle" font-family="ui-monospace,monospace" font-size="8.5" font-weight="700" fill="#166534">%s</text>`,
				netAttr, mx, my, netAttr)
		}
	}

	// 3. Components & non-suppressed terminals
	for _, z := range out.Zones {
		placed, ok := rectByZone[z.Name]
		if !ok {
			continue
		}
		offX := placed.Rect.MinX + z.ContentOrigin[0] - z.Content.MinX
		offY := placed.Rect.MinY + z.ContentOrigin[1] - z.Content.MinY

		for _, g := range z.Groups {
			absBody := layoutBBox{
				MinX: g.Body.MinX + offX, MinY: g.Body.MinY + offY,
				MaxX: g.Body.MaxX + offX, MaxY: g.Body.MaxY + offY,
			}
			bx, by, bw, bh := svgRect(sheet, absBody)
			fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2" fill="#FFFBEB" stroke="#7F1D1D" stroke-width="1.5"/>`,
				bx, by, bw, bh)
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" font-family="ui-monospace,monospace" font-size="10" font-weight="700" fill="#0F172A">%s</text>`,
				bx+3, by+12, html.EscapeString(g.Designator))

			desUpper := strings.ToUpper(g.Designator)
			me, hasExec := execByDesig[desUpper]
			for ti, t := range g.Terms {
				px := t.PinX + offX - sheet.MinX
				py := svgY(sheet, t.PinY+offY)
				fmt.Fprintf(&sb, `<circle class="net-item" data-net="%s" cx="%.1f" cy="%.1f" r="2.1" fill="#DC2626"/>`,
					html.EscapeString(t.Net), px, py)

				// Skip redundant netport stub if this pin is directly wired by directRoutes
				isDirect := false
				if hasExec && ti < len(me.Terms) && me.Terms[ti].Net == t.Net {
					isDirect = suppressedPins[fmt.Sprintf("%s:%s", desUpper, me.Terms[ti].Pin)]
				} else if hasExec {
					for _, et := range me.Terms {
						if et.Net == t.Net && et.Dir == t.Dir && suppressedPins[fmt.Sprintf("%s:%s", desUpper, et.Pin)] {
							isDirect = true
							break
						}
					}
				}
				if isDirect {
					continue
				}

				ax, ay := px, py
				stub := t.Offset
				if stub <= 0 {
					stub = 20
				}
				switch t.Dir {
				case "left":
					ax -= stub
				case "right":
					ax += stub
				case "up":
					ay -= stub
				case "down":
					ay += stub
				}
				col := netStrokeColor(t.Net)
				fmt.Fprintf(&sb, `<line class="net-item" data-net="%s" x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.6" stroke-linecap="round"/>`,
					html.EscapeString(t.Net), px, py, ax, ay, col)
				renderTerminalSymbol(&sb, ax, ay, t.Dir, t.Kind, t.Net)
			}
		}
	}

	sb.WriteString(`</g></svg>`)
	return sb.String()
}

// RenderDiffSVG renders a side-by-side Before / After comparison SVG (default style).
func RenderDiffSVG(comps []layoutComp, wires []schGroupWire, out *zoneArrangeOut) string {
	tpl, _ := LookupTemplate("modular-decoupled")
	return RenderDiffSVGStyled(comps, wires, out, tpl, nil, nil, nil)
}

// RenderDiffSVGStyled renders a side-by-side Before / After comparison SVG using the template style.
func RenderDiffSVGStyled(comps []layoutComp, wires []schGroupWire, out *zoneArrangeOut, tpl LayoutTemplate, directRoutes []DirectWireRoute, suppressedPins map[string]bool, execs []MemberExec) string {
	sheet := out.Sheet
	w := sheet.MaxX - sheet.MinX
	h := sheet.MaxY - sheet.MinY
	gap := 40.0
	totalW := w*2 + gap + 40
	totalH := h + 40

	before := RenderBeforeSVG(comps, wires, out)
	after := RenderAfterSVGStyled(out, tpl, directRoutes, suppressedPins, execs)
	strip := func(s string) string {
		i := strings.Index(s, "<g ")
		j := strings.LastIndex(s, "</svg>")
		if i >= 0 && j > i {
			return s[i:j]
		}
		return s
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-20 -20 %.1f %.1f" width="100%%" height="100%%">`, totalW, totalH)
	sb.WriteString(strip(before))
	fmt.Fprintf(&sb, `<g transform="translate(%.1f, 0)">`, w+gap)
	sb.WriteString(strip(after))
	sb.WriteString(`</g></svg>`)
	return sb.String()
}
