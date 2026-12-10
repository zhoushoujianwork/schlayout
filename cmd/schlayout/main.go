package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/zhoushoujianwork/schlayout/pkg/eprj3"
	"github.com/zhoushoujianwork/schlayout/pkg/layout"
	"github.com/zhoushoujianwork/schlayout/pkg/lcedacli"
	"github.com/zhoushoujianwork/schlayout/pkg/mcp"
)

const version = "0.6.0"

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		usage()
		return
	}
	var err error
	switch os.Args[1] {
	case "version":
		fmt.Println("schlayout", version)
		return
	case "templates":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(layout.BuiltinTemplates())
		return
	case "plan":
		err = runPlan(os.Args[2:])
	case "inspect":
		err = runInspect(os.Args[2:])
	case "run":
		err = runEprj3(os.Args[2:])
	case "mcp":
		err = runMCP()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `schlayout %s — Deterministic schematic zoned auto-layout engine (Pure Go + .eprj3 + LCEDA-Pro CLI + MCP)

Usage:
  schlayout inspect --eprj3 <project.eprj3|dir> [--json]
  schlayout run --eprj3 <project.eprj3|dir> [options]
  schlayout plan --scene <scene.json> [options]
  schlayout mcp
  schlayout templates
  schlayout version

Commands:
  inspect    Offline inspect an EasyEDA Pro .eprj3 folder project directly from disk (no EasyEDA required)
  run        Drive official LCEDA-Pro --headless CLI on a real .eprj3 project (capture -> plan -> apply/verify/rollback)
  plan       Run deterministic layout solver offline on an easyeda.sch.scene/v1 JSON snapshot
  mcp        Start stdio JSON-RPC 2.0 MCP Server for AI coding/EDA agents (Claude Code, Codex, Antigravity, etc.)
  templates  List the 4 built-in declarative layout templates (schlayout.template/v1)
  version    Print version
`, version)
}

func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	eprj3Path := fs.String("eprj3", "", "path to .eprj3 folder or <name>.eprj3 manifest")
	asJSON := fs.Bool("json", false, "output JSON to stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*eprj3Path) == "" {
		return fmt.Errorf("--eprj3 is required")
	}
	info, err := eprj3.Inspect(*eprj3Path)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(info)
	}
	fmt.Printf("project=%s format=%s pages=%d pcbs=%d panels=%d\nmanifest=%s\n",
		info.Name, info.Format, len(info.Pages), len(info.PCBs), len(info.Panels), info.ManifestPath)
	for _, p := range info.Pages {
		fmt.Printf("  - %s/%s (%s) uuid=%s symbols=%d comps=%d wires=%d designators=%v\n",
			p.Schematic, p.Page, p.RelPath, p.DocUUID, p.SymbolCount, p.ComponentCount, p.WireCount, p.Designators)
	}
	return nil
}

func runEprj3(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	eprj3Path := fs.String("eprj3", "", "path to .eprj3 folder or <name>.eprj3 manifest (required)")
	page := fs.String("page", "", "schematic page name or UUID (default: first page)")
	templateID := fs.String("template", "modular-decoupled", "layout template ID")
	edaBin := fs.String("eda-bin", "", "path to official LCEDA-Pro / easyeda-pro binary")
	apply := fs.Bool("apply", false, "write planned layout to live .eprj3 canvas with netlist equivalence verification")
	rollback := fs.Bool("rollback", false, "with --apply: roll back after proving netlist equivalence (non-destructive check)")
	drawFrames := fs.Bool("draw-frames", true, "draw zone frames when applying")
	sceneOut := fs.String("scene-out", "", "save captured easyeda.sch.scene/v1 JSON to path")
	diffSVG := fs.String("diff-svg", "", "write side-by-side BEFORE/AFTER comparison SVG to path")
	afterSVG := fs.String("svg", "", "write AFTER-only SVG to path")
	beforePNG := fs.String("before-png", "", "export live EasyEDA PNG before apply")
	afterPNG := fs.String("after-png", "", "export live EasyEDA PNG after apply")
	timeoutSec := fs.Int("timeout", 90, "timeout in seconds")
	asJSON := fs.Bool("json", false, "output structured JSON report to stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*eprj3Path) == "" {
		return fmt.Errorf("--eprj3 is required")
	}

	res, err := lcedacli.RunEprj3(context.Background(), lcedacli.RunOptions{
		Eprj3Path:    *eprj3Path,
		Page:         *page,
		Template:     *templateID,
		EdaBin:       *edaBin,
		Apply:        *apply,
		Rollback:     *rollback,
		DrawFrames:   *drawFrames,
		SceneOut:     *sceneOut,
		DiffSVGOut:   *diffSVG,
		AfterSVGOut:  *afterSVG,
		BeforePNGOut: *beforePNG,
		AfterPNGOut:  *afterPNG,
		Timeout:      time.Duration(*timeoutSec) * time.Second,
	})
	if res != nil && *asJSON {
		compact := *res
		compact.PlanResp = nil
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(compact)
		return err
	}
	if err != nil {
		return err
	}
	fmt.Printf("project=%s page=%s template=%s verdict=%s applyReady=%v zones=%d parts=%d directWires=%d netLabels=%d area=%.1f%% totalMs=%.0f\n",
		res.Project.Name, res.Page, res.Template.ID, res.Summary.Verdict, res.Summary.ApplyReady,
		res.Summary.ZoneCount, res.Summary.PartCount, res.Summary.DirectWireNets, res.Summary.NetLabelCount,
		res.Summary.AreaReductionPct, res.TimingMs["totalMs"])
	if res.Apply != nil {
		fmt.Printf("apply: ok=%v moved=%d stubs=%d directWires=%d frames=%d netlistEquivalent=%v saved=%v rolledBack=%v\n",
			res.Apply.OK, res.Apply.MovedCount, res.Apply.StubsCreated, res.Apply.DirectWiresCreated,
			res.Apply.FramesCreated, res.Apply.NetlistEquivalent, res.Apply.Saved, res.Apply.RolledBack)
	}
	return nil
}

func runMCP() error {
	srv := &mcp.Server{Version: version}
	return srv.ServeStdio(context.Background(), os.Stdin, os.Stdout)
}

func runPlan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	scenePath := fs.String("scene", "", "path to easyeda.sch.scene/v1 JSON")
	templateArg := fs.String("template", "modular-decoupled", "template ID or JSON file path")
	asJSON := fs.Bool("json", false, "output JSON to stdout")
	outPath := fs.String("out", "", "write JSON response to path")
	svgPath := fs.String("svg", "", "write after SVG to path")
	diffSVGPath := fs.String("diff-svg", "", "write side-by-side before/after SVG to path")
	noDecouple := fs.Bool("no-decouple", false, "disable wire decoupling")
	noExec := fs.Bool("no-exec", false, "omit apply exec instructions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *scenePath == "" {
		return fmt.Errorf("--scene is required")
	}
	opts := layout.DefaultPlanOptions()
	if _, ok := layout.LookupTemplate(*templateArg); ok {
		opts.Template = *templateArg
	} else {
		custom, err := layout.LoadTemplateFile(*templateArg)
		if err != nil {
			return err
		}
		opts.CustomTemplate = &custom
	}
	opts.DecoupleWires = !*noDecouple
	opts.IncludeExec = !*noExec
	opts.IncludeSVG = *svgPath != "" || *diffSVGPath != "" || *asJSON || *outPath != ""

	resp, err := layout.PlanFile(*scenePath, opts)
	if err != nil {
		return err
	}
	if *svgPath != "" {
		if err := os.WriteFile(*svgPath, []byte(resp.SVGAfter), 0o644); err != nil {
			return fmt.Errorf("write --svg: %w", err)
		}
	}
	if *diffSVGPath != "" {
		if err := os.WriteFile(*diffSVGPath, []byte(resp.SVGDiff), 0o644); err != nil {
			return fmt.Errorf("write --diff-svg: %w", err)
		}
	}
	if *outPath != "" {
		raw, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*outPath, raw, 0o644); err != nil {
			return fmt.Errorf("write --out: %w", err)
		}
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(resp)
	}
	fmt.Printf("template=%s verdict=%s zones=%d parts=%d directWires=%d netLabels=%d area=%.0f->%.0f (%.1f%%) applyReady=%v\n\n%s",
		resp.Summary.TemplateID, resp.Summary.Verdict, resp.Summary.ZoneCount, resp.Summary.PartCount,
		resp.Summary.DirectWireNets, resp.Summary.NetLabelCount, resp.Summary.RawZoneArea,
		resp.Summary.PlannedZoneArea, resp.Summary.AreaReductionPct, resp.Summary.ApplyReady, layout.FormatReport(resp.Plan))
	return nil
}
