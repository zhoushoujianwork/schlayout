package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/zhoushoujianwork/schlayout/pkg/layout"
)

const version = "0.5.0"

func main() {
	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		usage()
		return
	}
	switch os.Args[1] {
	case "version":
		fmt.Println("schlayout", version)
	case "templates":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(layout.BuiltinTemplates())
	case "plan":
		if err := runPlan(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `schlayout %s — Deterministic schematic zoned auto-layout engine

Usage:
  schlayout plan --scene <scene.json> [options]
  schlayout templates
  schlayout version

Options for plan:
  --scene <path>      Input easyeda.sch.scene/v1 JSON file (required)
  --template <id|file> Layout template ID (modular-decoupled | direct-wire-local | compact-mixed | single-function-page) or JSON file
  --json              Emit full schlayout.plan/v1 JSON to stdout
  --out <path>        Write full JSON plan to file
  --svg <path>        Write AFTER layout SVG to file
  --diff-svg <path>   Write side-by-side BEFORE/AFTER comparison SVG to file
  --no-decouple       Disable direct cross-zone wire decoupling
  --no-exec           Omit per-component apply instructions
`, version)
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
