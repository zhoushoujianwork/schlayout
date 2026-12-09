package layout_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/schlayout/pkg/layout"
)

func TestPlanMessyMCUPowerScene(t *testing.T) {
	scenePath := filepath.Join("..", "..", "testdata", "messy_mcu_power.scene.json")
	resp, err := layout.PlanFile(scenePath, layout.DefaultPlanOptions())
	if err != nil {
		t.Fatalf("PlanFile failed: %v", err)
	}
	if resp.Schema != layout.ResponseSchema {
		t.Fatalf("schema=%q want %q", resp.Schema, layout.ResponseSchema)
	}
	if resp.Summary.Verdict != "pass" || !resp.Summary.ApplyReady {
		t.Fatalf("verdict=%q applyReady=%v refusal=%q", resp.Summary.Verdict, resp.Summary.ApplyReady, resp.Plan.ApplyRefusal)
	}
	if resp.Summary.ZoneCount < 2 || resp.Summary.UnzonedParts != 0 || resp.Summary.DecoupledNets < 2 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	if len(resp.Exec) != resp.Summary.PartCount {
		t.Fatalf("exec count=%d want partCount=%d", len(resp.Exec), resp.Summary.PartCount)
	}
	if !strings.Contains(resp.SVGBefore, "<svg") || !strings.Contains(resp.SVGAfter, "<svg") || !strings.Contains(resp.SVGDiff, "<svg") {
		t.Fatal("missing SVG outputs")
	}

	// Verify determinism across runs.
	resp2, err := layout.PlanFile(scenePath, layout.DefaultPlanOptions())
	if err != nil {
		t.Fatalf("second PlanFile failed: %v", err)
	}
	b1, _ := json.Marshal(resp)
	b2, _ := json.Marshal(resp2)
	if string(b1) != string(b2) {
		t.Fatal("planner output is not deterministic across identical runs")
	}
}

func TestPlanReal17PartCeshiP1AndPinning(t *testing.T) {
	scenePath := filepath.Join("..", "..", "testdata", "ceshi_p1_real.scene.json")
	resp, err := layout.PlanFile(scenePath, layout.DefaultPlanOptions())
	if err != nil {
		t.Fatalf("PlanFile ceshi_p1 failed: %v", err)
	}
	if resp.Summary.Verdict != "pass" || !resp.Summary.ApplyReady {
		t.Fatalf("verdict=%q applyReady=%v refusal=%q", resp.Summary.Verdict, resp.Summary.ApplyReady, resp.Plan.ApplyRefusal)
	}
	if resp.Summary.PartCount != 17 || resp.Summary.ZoneCount != 2 || resp.Summary.DecoupledNets != 4 {
		t.Fatalf("unexpected ceshi_p1 summary: %+v", resp.Summary)
	}

	// Pin auto_U1 shifted right within the lower-left bay (keeping gutter clear of keepout minX=468).
	opts := layout.DefaultPlanOptions()
	opts.Pins = map[string][2]float64{"auto_U1": {60, 35}}
	pinned, err := layout.PlanFile(scenePath, opts)
	if err != nil {
		t.Fatalf("pinned PlanFile failed: %v", err)
	}
	if pinned.Summary.Verdict != "pass" {
		t.Fatalf("pinned verdict=%q\n%s", pinned.Summary.Verdict, layout.FormatReport(pinned.Plan))
	}
	foundPinned := false
	for _, p := range pinned.Plan.Arrange.Placed {
		if p.Name == "auto_U1" && p.Edge == "pinned" {
			foundPinned = true
		}
	}
	if !foundPinned {
		t.Fatalf("expected auto_U1 to have edge=pinned, placed=%+v", pinned.Plan.Arrange.Placed)
	}
}

func TestAllFourLayoutTemplatesDifferMeaningfully(t *testing.T) {
	scenes := []string{
		filepath.Join("..", "..", "testdata", "messy_mcu_power.scene.json"),
		filepath.Join("..", "..", "testdata", "ceshi_p1_real.scene.json"),
	}
	templates := layout.BuiltinTemplates()
	if len(templates) != 4 {
		t.Fatalf("expected 4 builtin templates, got %d", len(templates))
	}
	for _, sc := range scenes {
		byID := map[string]*layout.PlanResponse{}
		for _, tpl := range templates {
			opts := layout.DefaultPlanOptions()
			opts.Template = tpl.ID
			resp, err := layout.PlanFile(sc, opts)
			if err != nil {
				t.Fatalf("%s / %s failed: %v", filepath.Base(sc), tpl.ID, err)
			}
			if resp.Summary.Verdict != "pass" {
				t.Fatalf("%s / %s verdict=%s\n%s", filepath.Base(sc), tpl.ID, resp.Summary.Verdict, layout.FormatReport(resp.Plan))
			}
			byID[tpl.ID] = resp
			t.Logf("%-28s | %-20s | zones=%d area=%.0f (-%.1f%%) direct=%d labels=%d",
				filepath.Base(sc), tpl.ID, resp.Summary.ZoneCount, resp.Summary.PlannedZoneArea,
				resp.Summary.AreaReductionPct, resp.Summary.DirectWireNets, resp.Summary.NetLabelCount)
		}
		// direct-wire-local must produce direct orthogonal routes and strictly fewer net labels than modular-decoupled.
		dec := byID["modular-decoupled"]
		dir := byID["direct-wire-local"]
		if dir.Summary.DirectWireNets == 0 {
			t.Fatalf("%s: expected direct-wire-local to keep >=1 direct wire net", filepath.Base(sc))
		}
		if dir.Summary.NetLabelCount >= dec.Summary.NetLabelCount {
			t.Fatalf("%s: expected direct-wire-local labels (%d) < modular-decoupled labels (%d)",
				filepath.Base(sc), dir.Summary.NetLabelCount, dec.Summary.NetLabelCount)
		}
		// compact-mixed must have smaller planned zone area than modular-decoupled.
		cmp := byID["compact-mixed"]
		if cmp.Summary.PlannedZoneArea >= dec.Summary.PlannedZoneArea {
			t.Fatalf("%s: expected compact-mixed area (%.0f) < modular-decoupled area (%.0f)",
				filepath.Base(sc), cmp.Summary.PlannedZoneArea, dec.Summary.PlannedZoneArea)
		}
	}
}

func TestRealESP32P2USBCrossingAllTemplates(t *testing.T) {
	scenePath := filepath.Join("..", "..", "testdata", "esp32_p2_usb_real.scene.json")
	for _, tpl := range layout.BuiltinTemplates() {
		opts := layout.DefaultPlanOptions()
		opts.Template = tpl.ID
		opts.IncludeSVG = false
		resp, err := layout.PlanFile(scenePath, opts)
		if err != nil {
			t.Fatalf("PlanFile esp32_p2 / %s failed: %v", tpl.ID, err)
		}
		if resp.Summary.Verdict != "pass" || !resp.Summary.ApplyReady {
			t.Fatalf("%s: verdict=%q applyReady=%v refusal=%q\n%s",
				tpl.ID, resp.Summary.Verdict, resp.Summary.ApplyReady, resp.Plan.ApplyRefusal, layout.FormatReport(resp.Plan))
		}
		if resp.Summary.PartCount != 16 || resp.Summary.ZoneCount != 2 {
			t.Fatalf("%s: unexpected esp32_p2 summary: %+v", tpl.ID, resp.Summary)
		}
		if resp.Summary.AreaReductionPct < 45.0 {
			t.Fatalf("%s: expected area reduction >= 45%%, got %.1f%%", tpl.ID, resp.Summary.AreaReductionPct)
		}
	}
}

func TestRealOfficialBadge294Parts(t *testing.T) {
	scenePath := filepath.Join("..", "..", "testdata", "official_badge_294p.scene.json")
	opts := layout.DefaultPlanOptions()
	opts.Template = "modular-decoupled"
	opts.IncludeSVG = false
	resp, err := layout.PlanFile(scenePath, opts)
	if err != nil {
		t.Fatalf("PlanFile official_badge_294p failed: %v", err)
	}
	if resp.Summary.Verdict != "pass" || !resp.Summary.ApplyReady {
		t.Fatalf("verdict=%q applyReady=%v refusal=%q\n%s",
			resp.Summary.Verdict, resp.Summary.ApplyReady, resp.Plan.ApplyRefusal, layout.FormatReport(resp.Plan))
	}
	if resp.Summary.PartCount != 294 || resp.Summary.UnzonedParts != 0 {
		t.Fatalf("unexpected official_badge summary: %+v", resp.Summary)
	}
	if resp.Summary.ZoneCount > 12 {
		t.Fatalf("expected wire-net autogrouping to avoid fragmentation (<=12 zones), got %d", resp.Summary.ZoneCount)
	}
	preserved := 0
	for _, dr := range resp.DirectRoutes {
		if dr.PreservedBus {
			preserved++
		}
	}
	if preserved < 40 {
		t.Fatalf("expected >=40 preserved rigid LED matrix buses, got %d", preserved)
	}
	if resp.Summary.NetLabelCount > 220 {
		t.Fatalf("expected rigid bus preservation to cut labels <=220, got %d", resp.Summary.NetLabelCount)
	}
}

func TestPinlessScenePreflightDiagnostic(t *testing.T) {
	raw := []byte(`{
		"schema": "easyeda.sch.scene/v1",
		"project": "pinless_legacy",
		"components": [
			{"primitiveId":"s1","componentType":"sheet","x":0,"y":0,"bbox":{"minX":0,"minY":0,"maxX":1170,"maxY":825}},
			{"primitiveId":"p1","designator":"U1","componentType":"part","x":100,"y":100,"bbox":{"minX":80,"minY":80,"maxX":120,"maxY":120},"pins":[]},
			{"primitiveId":"p2","designator":"R1","componentType":"part","x":200,"y":100,"bbox":{"minX":190,"minY":95,"maxX":210,"maxY":105},"pins":[]},
			{"primitiveId":"p3","designator":"C1","componentType":"part","x":300,"y":100,"bbox":{"minX":290,"minY":95,"maxX":310,"maxY":105},"pins":[]}
		],
		"wires": []
	}`)
	resp, err := layout.PlanBytes(raw, layout.DefaultPlanOptions())
	if err != nil {
		t.Fatalf("PlanBytes pinless failed: %v", err)
	}
	if resp.Summary.ApplyReady {
		t.Fatalf("expected pinless scene to be refused (applyReady=false)")
	}
	if !strings.Contains(resp.Plan.ApplyRefusal, "缺少引脚几何") {
		t.Fatalf("expected pinless diagnostic refusal, got %q", resp.Plan.ApplyRefusal)
	}
}
