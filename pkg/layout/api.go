package layout

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
)

const (
	// SceneSchema is the canonical offline schematic page input schema.
	SceneSchema = zoneArrangeSceneFileSchema // "easyeda.sch.scene/v1"
	// ResponseSchema is the canonical schlayout planning response schema.
	ResponseSchema = "schlayout.plan/v1"
)

// PlanOptions controls how a schematic scene is planned.
type PlanOptions struct {
	// Template selects a built-in layout template ID (e.g. "modular-decoupled",
	// "direct-wire-local", "compact-mixed", "single-function-page").
	Template string `json:"template,omitempty"`
	// CustomTemplate optionally overrides Template with a full declarative spec.
	CustomTemplate *LayoutTemplate `json:"customTemplate,omitempty"`
	// AutoGroup automatically clusters parts around core chips and exclusive
	// peripherals when no explicit zone claims exist. Defaults to true if
	// Zones is empty.
	AutoGroup bool `json:"autoGroup"`
	// DecoupleWires converts long direct cross-zone wires into safe net ports
	// without colliding with existing projectNets.
	DecoupleWires bool `json:"decoupleWires"`
	// Pins fixes specific zones at user-chosen lower-left sheet coordinates.
	Pins map[string][2]float64 `json:"pins,omitempty"`
	// Zones optionally provides explicit zone claims (zone name -> part list).
	Zones map[string][]string `json:"zones,omitempty"`
	// IncludeExec attaches deterministic per-component apply instructions.
	IncludeExec bool `json:"includeExec"`
	// IncludeSVG renders before, after, and side-by-side comparison SVGs.
	IncludeSVG bool `json:"includeSvg"`
}

// DefaultPlanOptions returns recommended defaults for organizing a messy sheet.
func DefaultPlanOptions() PlanOptions {
	return PlanOptions{
		Template:      "modular-decoupled",
		AutoGroup:     true,
		DecoupleWires: true,
		IncludeExec:   true,
		IncludeSVG:    true,
	}
}

// TermExec is one deterministic pin-level connection instruction for apply hosts.
type TermExec struct {
	Pin         string  `json:"pin"`
	Kind        string  `json:"kind"`
	Net         string  `json:"net"`
	Dir         string  `json:"dir"`
	LabelRot    float64 `json:"labelRot"`
	Offset      float64 `json:"offset,omitempty"`
	ExpectUpper bool    `json:"expectUpper,omitempty"`
	Jog         string  `json:"jog,omitempty"`
	DirectWired bool    `json:"directWired,omitempty"`
}

// MemberExec is one deterministic component-level move/reconnect instruction.
type MemberExec struct {
	Designator  string     `json:"designator"`
	PrimitiveID string     `json:"primitiveId"`
	OrigX       float64    `json:"origX"`
	OrigY       float64    `json:"origY"`
	OrigRot     float64    `json:"origRot"`
	DX          float64    `json:"dx"`
	DY          float64    `json:"dy"`
	Rotate      bool       `json:"rotate,omitempty"`
	TargetCX    float64    `json:"targetCx,omitempty"`
	TargetCY    float64    `json:"targetCy,omitempty"`
	Terms       []TermExec `json:"terms,omitempty"`
}

// PlanSummary reports high-level before/after layout metrics.
type PlanSummary struct {
	TemplateID       string  `json:"templateId"`
	Verdict          string  `json:"verdict"`
	ZoneCount        int     `json:"zoneCount"`
	PartCount        int     `json:"partCount"`
	WireCount        int     `json:"wireCount"`
	DecoupledNets    int     `json:"decoupledNets"`
	DirectWireNets   int     `json:"directWireNets"`
	NetLabelCount    int     `json:"netLabelCount"`
	RetainedZones    int     `json:"retainedZones"`
	UnzonedParts     int     `json:"unzonedParts"`
	RawZoneArea      float64 `json:"rawZoneArea"`
	PlannedZoneArea  float64 `json:"plannedZoneArea"`
	AreaReductionPct float64 `json:"areaReductionPct"`
	ApplyReady       bool    `json:"applyReady"`
}

// PlanResponse is the complete public output of PlanBytes / PlanFile.
type PlanResponse struct {
	Schema       string            `json:"schema"`
	Template     LayoutTemplate    `json:"template"`
	Plan         *zoneArrangeOut   `json:"plan"`
	Summary      PlanSummary       `json:"summary"`
	Exec         []MemberExec      `json:"exec,omitempty"`
	DirectRoutes []DirectWireRoute `json:"directRoutes,omitempty"`
	SVGBefore    string            `json:"svgBefore,omitempty"`
	SVGAfter     string            `json:"svgAfter,omitempty"`
	SVGDiff      string            `json:"svgDiff,omitempty"`
}

// ParseSceneBytes decodes and validates an easyeda.sch.scene/v1 payload without
// touching the filesystem (suitable for WASM, HTTP, and library callers).
func parseSceneBytes(raw []byte) (zaInput, error) {
	var f zoneArrangeSceneFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return zaInput{}, fmt.Errorf("parse scene: %w", err)
	}
	if f.Schema != zoneArrangeSceneFileSchema {
		return zaInput{}, fmt.Errorf("scene schema %q is not %s", f.Schema, zoneArrangeSceneFileSchema)
	}
	if len(f.Components) == 0 {
		return zaInput{}, fmt.Errorf("scene has no components")
	}
	comps, err := parseLayoutComps(map[string]any{"components": f.Components})
	if err != nil {
		return zaInput{}, fmt.Errorf("scene components: %w", err)
	}
	for _, c := range comps {
		if len(c.GeometryErrors) > 0 {
			return zaInput{}, fmt.Errorf("scene component %q: %s", zaSceneLabel(c.Designator, c.ID), strings.Join(c.GeometryErrors, "; "))
		}
	}
	wires := parseSchWirePolylines(f.Wires, "primitiveId")
	if len(wires) != len(f.Wires) {
		return zaInput{}, fmt.Errorf("scene wires: %d of %d records are invalid", len(f.Wires)-len(wires), len(f.Wires))
	}
	names, pinNet := map[string]bool{}, map[string]string{}
	for _, n := range f.ProjectNets {
		if n = strings.TrimSpace(n); n != "" {
			names[n] = true
		}
	}
	for _, w := range wires {
		if w.Net != "" {
			names[w.Net] = true
		}
	}
	for _, item := range f.Components {
		m, _ := item.(map[string]any)
		if n := strings.TrimSpace(asString(m["net"])); n != "" {
			names[n] = true
		}
		des := strings.TrimSpace(asString(m["designator"]))
		pins, _ := m["pins"].([]any)
		for _, p := range pins {
			pm, _ := p.(map[string]any)
			net, num := strings.TrimSpace(asString(pm["net"])), strings.TrimSpace(asString(pm["pinNumber"]))
			if net == "" {
				continue
			}
			names[net] = true
			if des != "" && num != "" {
				pinNet[strings.ToUpper(des+":"+num)] = net
			}
		}
	}
	return zaInput{
		project:   zaSceneLabel(f.Project, "scene"),
		comps:     comps,
		wires:     wires,
		wireRead:  schWireReadScene,
		noteSizes: map[string]zoneNoteSize{},
		nets: zaNetSource{
			project: func() (map[string]bool, bool) { return names, true },
			pinNet:  func() (map[string]string, bool) { return pinNet, true },
		},
	}, nil
}

func resolvePlanTemplate(opts PlanOptions) (LayoutTemplate, error) {
	if opts.CustomTemplate != nil {
		t := *opts.CustomTemplate
		if t.Schema == "" {
			t.Schema = TemplateSchema
		}
		if err := ValidateTemplate(t); err != nil {
			return LayoutTemplate{}, err
		}
		return t, nil
	}
	t, ok := LookupTemplate(opts.Template)
	if !ok {
		return LayoutTemplate{}, fmt.Errorf("unknown layout template %q", opts.Template)
	}
	return t, nil
}

func countParts(comps []layoutComp) []string {
	var parts []string
	for _, c := range comps {
		if c.ComponentType == "part" || c.ComponentType == "" {
			if d := strings.ToUpper(strings.TrimSpace(label(c))); d != "" {
				parts = append(parts, d)
			}
		}
	}
	sort.Strings(parts)
	return parts
}

// PlanBytes runs the full deterministic two-phase schematic layout engine on
// raw scene JSON bytes using the selected LayoutTemplate.
func PlanBytes(sceneRaw []byte, opts PlanOptions) (*PlanResponse, error) {
	tpl, err := resolvePlanTemplate(opts)
	if err != nil {
		return nil, err
	}
	in, err := parseSceneBytes(sceneRaw)
	if err != nil {
		return nil, err
	}
	// Preflight diagnostic: detect legacy/incomplete scenes where most parts have 0 pins.
	totalParts, pinlessParts := 0, 0
	for _, c := range in.comps {
		if c.ComponentType == "part" || c.ComponentType == "" {
			totalParts++
			if len(c.Pins) == 0 {
				pinlessParts++
			}
		}
	}
	pinlessWarning := ""
	if totalParts >= 2 && pinlessParts*2 > totalParts {
		pinlessWarning = fmt.Sprintf("场景中 %d/%d 个器件缺少引脚几何与网络数据（常见于旧版 .eprj2 导入或未完整采集），无法安全自动分组与重建连线", pinlessParts, totalParts)
	}
	if len(opts.Zones) > 0 {
		in.zones = make(map[string]*schZoneClaim, len(opts.Zones))
		for zName, parts := range opts.Zones {
			cp := make([]string, len(parts))
			for i, p := range parts {
				cp[i] = strings.ToUpper(strings.TrimSpace(p))
			}
			in.zones[zName] = &schZoneClaim{Zone: zName, Parts: cp}
		}
	} else if tpl.Grouping == "single-cluster" {
		allParts := countParts(in.comps)
		if len(allParts) > 0 && (tpl.MaxSingleClusterParts == 0 || len(allParts) <= tpl.MaxSingleClusterParts) {
			in.zones = map[string]*schZoneClaim{
				"compact_main": {Zone: "compact_main", Parts: allParts},
			}
		}
	}

	autoOn := len(in.zones) == 0 && (opts.AutoGroup || tpl.Grouping == "core-peripheral")

	var pinReq *zoneArrangePins
	if len(opts.Pins) > 0 {
		hash := zoneArrangeSceneHash(in.zones, in.comps, in.wires, in.noteSizes)
		pinZones := make(map[string]zonePinXY, len(opts.Pins))
		for k, xy := range opts.Pins {
			pinZones[k] = zonePinXY{X: xy[0], Y: xy[1]}
		}
		pinReq = &zoneArrangePins{
			Schema:             zoneArrangePinsSchema,
			PageSemanticSha256: hash,
			Zones:              pinZones,
		}
	}

	pOpts := tpl.partitionOpts()
	// Always decouple internally during placement so Phase A/B can move parts freely,
	// then re-synthesize clean orthogonal direct wires according to tpl.WiringPolicy.
	decoupleInPlanner := opts.DecoupleWires || tpl.WiringPolicy != "decouple-all"
	out, scene, err := planZoneArrangeInput(in, pOpts, pinReq, zaAutoReq{On: autoOn}, decoupleInPlanner)
	if err != nil {
		return nil, err
	}
	// If single-cluster compact packing couldn't fit the sheet, cleanly fall back to core-peripheral zones with compact density.
	if out.Verdict != "pass" && len(opts.Zones) == 0 && tpl.Grouping == "single-cluster" && len(in.zones) == 1 {
		in.zones = nil
		if retryOut, retryScene, rerr := planZoneArrangeInput(in, pOpts, pinReq, zaAutoReq{On: true}, decoupleInPlanner); rerr == nil && retryOut.Verdict == "pass" {
			out, scene = retryOut, retryScene
		}
	}

	if pinlessWarning != "" {
		if out.ApplyRefusal == "" {
			out.ApplyRefusal = pinlessWarning
		}
		if out.Verdict != "pass" && out.Arrange.Tried == "" {
			out.Arrange.Tried = pinlessWarning
		}
	}

	resp := &PlanResponse{
		Schema:   ResponseSchema,
		Template: tpl,
		Plan:     out,
	}

	// Build Exec instructions first (needed by direct-wire synthesis as well).
	var builtExec []MemberExec
	if out.Verdict == "pass" && out.ApplyRefusal == "" && scene != nil {
		if rawExec, _, eerr := zaaBuildExec(out, scene, pOpts); eerr == nil {
			builtExec = make([]MemberExec, 0, len(rawExec))
			for _, m := range rawExec {
				me := MemberExec{
					Designator:  m.Desig,
					PrimitiveID: m.PrimID,
					OrigX:       m.OrigX,
					OrigY:       m.OrigY,
					OrigRot:     m.OrigRot,
					DX:          m.DX,
					DY:          m.DY,
					Rotate:      m.Rotate,
					TargetCX:    m.TargetCX,
					TargetCY:    m.TargetCY,
				}
				for _, t := range m.Terms {
					me.Terms = append(me.Terms, TermExec{
						Pin:         t.Pin,
						Kind:        t.Kind,
						Net:         t.Net,
						Dir:         t.Dir,
						LabelRot:    t.LabelRot,
						Offset:      t.Offset,
						ExpectUpper: t.ExpectUpper,
						Jog:         t.Jog,
					})
				}
				builtExec = append(builtExec, me)
			}
		}
	}

	// Preserve rigid internal bus wires on retained array zones (e.g. 16x8 LED matrices)
	// across ALL templates, then synthesize local orthogonal direct wires per template policy.
	preservedRoutes, preservedSuppressed := preserveRigidArrayBuses(out, in.comps, in.wires, builtExec)
	directRoutes, suppressedPins := synthesizeDirectWires(out, builtExec, tpl)
	if len(preservedRoutes) > 0 {
		directRoutes = append(preservedRoutes, directRoutes...)
		if suppressedPins == nil {
			suppressedPins = map[string]bool{}
		}
		for k, v := range preservedSuppressed {
			suppressedPins[k] = v
		}
	}
	resp.DirectRoutes = directRoutes

	labelCount := 0
	for i := range builtExec {
		desUpper := strings.ToUpper(builtExec[i].Designator)
		for j := range builtExec[i].Terms {
			ref := fmt.Sprintf("%s:%s", desUpper, builtExec[i].Terms[j].Pin)
			if suppressedPins[ref] {
				builtExec[i].Terms[j].DirectWired = true
			} else {
				labelCount++
			}
		}
	}
	if opts.IncludeExec {
		resp.Exec = builtExec
	}

	// Build summary metrics
	var rawArea, plannedArea float64
	var partCount, retained int
	for _, z := range out.Zones {
		rawArea += z.RawW * z.RawH
		plannedArea += z.FrameW * z.FrameH
		partCount += len(z.Groups)
		if z.Retained {
			retained++
		}
	}
	if labelCount == 0 {
		for _, z := range out.Zones {
			for _, g := range z.Groups {
				labelCount += len(g.Terms)
			}
		}
	}
	reduction := 0.0
	if rawArea > 0 {
		reduction = math.Round(((rawArea-plannedArea)/rawArea)*1000) / 10
	}
	resp.Summary = PlanSummary{
		TemplateID:       tpl.ID,
		Verdict:          out.Verdict,
		ZoneCount:        len(out.Zones),
		PartCount:        partCount,
		WireCount:        len(in.wires),
		DecoupledNets:    len(out.Decoupled) - len(directRoutes),
		DirectWireNets:   len(directRoutes),
		NetLabelCount:    labelCount,
		RetainedZones:    retained,
		UnzonedParts:     len(out.Unzoned),
		RawZoneArea:      math.Round(rawArea),
		PlannedZoneArea:  math.Round(plannedArea),
		AreaReductionPct: reduction,
		ApplyReady:       out.Verdict == "pass" && out.ApplyRefusal == "" && len(out.Unzoned) == 0,
	}

	if opts.IncludeSVG {
		resp.SVGBefore = RenderBeforeSVG(in.comps, in.wires, out)
		resp.SVGAfter = RenderAfterSVGStyled(out, tpl, directRoutes, suppressedPins, builtExec)
		resp.SVGDiff = RenderDiffSVGStyled(in.comps, in.wires, out, tpl, directRoutes, suppressedPins, builtExec)
	}

	return resp, nil
}

// PlanFile reads a scene JSON file from disk and runs PlanBytes.
func PlanFile(scenePath string, opts PlanOptions) (*PlanResponse, error) {
	raw, err := os.ReadFile(scenePath)
	if err != nil {
		return nil, fmt.Errorf("read scene file: %w", err)
	}
	return PlanBytes(raw, opts)
}

// FormatReport writes a concise human-readable layout report.
func FormatReport(out *zoneArrangeOut) string {
	var buf bytes.Buffer
	renderZoneArrange(out, &buf)
	return buf.String()
}
