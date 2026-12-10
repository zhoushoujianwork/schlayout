// Package lcedacli drives the official EasyEDA Pro v4 CLI (LCEDA-Pro / easyeda-pro)
// in headless mode to run SchLayout end-to-end against real .eprj3 folder projects:
// inspect -> open --headless -> captureActiveSheetScene -> Pure Go layout.PlanBytes ->
// optional applyPlanToCanvas + netlistDiff verification + save or rollback -> close session.
package lcedacli

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/zhoushoujianwork/schlayout/pkg/eprj3"
	"github.com/zhoushoujianwork/schlayout/pkg/layout"
)

//go:embed scripts/capture.js
var captureJS string

//go:embed scripts/apply.js
var applyJS string

// RunOptions controls an end-to-end official LCEDA-Pro CLI run against a real .eprj3 project.
type RunOptions struct {
	Eprj3Path    string // .eprj3 folder or <name>.eprj3 manifest path
	Page         string // optional schematic page title (defaults to first page)
	Template     string // layout template ID (default: modular-decoupled)
	EdaBin       string // optional explicit path to LCEDA-Pro / easyeda-pro binary
	Apply        bool   // execute plan on live canvas + netlist equivalence check
	Rollback     bool   // when Apply=true, roll back after verifying netlistDiff (non-destructive verification)
	DrawFrames   bool   // draw zone frames when applying
	SceneOut     string // optional path to save captured easyeda.sch.scene/v1 JSON
	DiffSVGOut   string // optional path to write Before/After diff SVG
	AfterSVGOut  string // optional path to write After-only SVG
	BeforePNGOut string // optional path to export live EasyEDA PNG before apply
	AfterPNGOut  string // optional path to export live EasyEDA PNG after apply
	Timeout      time.Duration
}

// ApplyReport summarizes live EasyEDA canvas mutation & netlist verification.
type ApplyReport struct {
	OK                 bool              `json:"ok"`
	RotationNegated    bool              `json:"rotationNegated"`
	WiresDeleted       int               `json:"wiresDeleted"`
	MarkersDeleted     int               `json:"markersDeleted"`
	MovedCount         int               `json:"movedCount"`
	StubsCreated       int               `json:"stubsCreated"`
	DirectWiresCreated int               `json:"directWiresCreated"`
	FramesCreated      int               `json:"framesCreated"`
	NetlistEquivalent  bool              `json:"netlistEquivalent"`
	NetlistDiff        map[string]any    `json:"netlistDiff,omitempty"`
	RolledBack         bool              `json:"rolledBack"`
	RollbackOK         bool              `json:"rollbackOk,omitempty"`
	RollbackNetlistEq  bool              `json:"rollbackNetlistEquivalent,omitempty"`
	Saved              bool              `json:"saved"`
	Errors             []string          `json:"errors,omitempty"`
}

// RunResult is the structured output of RunEprj3.
type RunResult struct {
	Schema      string               `json:"schema"`
	Project     *eprj3.ProjectInfo   `json:"project"`
	EdaBinary   string               `json:"edaBinary"`
	Page        string               `json:"page"`
	PageUUID    string               `json:"pageUuid"`
	Template    layout.LayoutTemplate `json:"template"`
	Summary     layout.PlanSummary   `json:"summary"`
	ApplyRefusal string              `json:"applyRefusal,omitempty"`
	Apply       *ApplyReport         `json:"apply,omitempty"`
	TimingMs    map[string]float64   `json:"timingMs"`
	PlanResp    *layout.PlanResponse `json:"planResponse,omitempty"`
}

// FindBinary discovers the official EasyEDA Pro CLI executable.
func FindBinary(explicit string) (string, error) {
	if p := strings.TrimSpace(explicit); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
		return "", fmt.Errorf("specified --eda-bin %q not found", p)
	}
	if env := strings.TrimSpace(os.Getenv("LCEDA_PRO_BIN")); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
			return env, nil
		}
	}
	candidates := []string{"lceda-pro", "easyeda-pro", "LCEDA-Pro"}
	for _, name := range candidates {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	if runtime.GOOS == "darwin" {
		macPaths := []string{
			"/Applications/嘉立创EDA(专业版).app/Contents/MacOS/LCEDA-Pro",
			"/Applications/LCEDA-Pro.app/Contents/MacOS/LCEDA-Pro",
			"/Applications/EasyEDA-Pro.app/Contents/MacOS/EasyEDA-Pro",
		}
		for _, p := range macPaths {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	return "", errors.New("official EasyEDA Pro CLI binary not found (set --eda-bin or LCEDA_PRO_BIN)")
}

type cliEnvelope struct {
	OK         bool            `json:"ok"`
	Value      json.RawMessage `json:"value"`
	Error      *cliError       `json:"error,omitempty"`
	DurationMs float64         `json:"durationMs,omitempty"`
}

type cliError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "ELECTRON_RUN_AS_NODE=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func runCLI(ctx context.Context, bin string, stdinText string, args ...string) (*cliEnvelope, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = cleanEnv()
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	raw := bytes.TrimSpace(stdout.Bytes())
	// Some Electron builds print extra lines before JSON; extract last JSON line if needed.
	var env cliEnvelope
	if len(raw) > 0 {
		if jerr := json.Unmarshal(raw, &env); jerr != nil {
			lines := bytes.Split(raw, []byte("\n"))
			for i := len(lines) - 1; i >= 0; i-- {
				if bytes.HasPrefix(bytes.TrimSpace(lines[i]), []byte("{")) {
					if json.Unmarshal(bytes.TrimSpace(lines[i]), &env) == nil {
						break
					}
				}
			}
		}
	}
	if err != nil {
		if env.Error != nil {
			return &env, fmt.Errorf("LCEDA-Pro %s failed: %s: %s", strings.Join(args[:minInt(len(args), 2)], " "), env.Error.Code, env.Error.Message)
		}
		return nil, fmt.Errorf("LCEDA-Pro %s failed: %w (stderr: %s)", strings.Join(args[:minInt(len(args), 2)], " "), err, strings.TrimSpace(stderr.String()))
	}
	if !env.OK && env.Error != nil {
		return &env, fmt.Errorf("LCEDA-Pro error %s: %s", env.Error.Code, env.Error.Message)
	}
	return &env, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// RunEprj3 runs the complete official LCEDA-Pro headless closed-loop on an .eprj3 project.
func RunEprj3(ctx context.Context, opts RunOptions) (*RunResult, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	timings := map[string]float64{}
	t0 := time.Now()

	proj, err := eprj3.Inspect(opts.Eprj3Path)
	if err != nil {
		return nil, fmt.Errorf("inspect .eprj3: %w", err)
	}
	timings["inspectMs"] = float64(time.Since(t0).Milliseconds())

	bin, err := FindBinary(opts.EdaBin)
	if err != nil {
		return nil, err
	}

	// 1. Open .eprj3 headlessly
	tOpen := time.Now()
	openEnv, err := runCLI(ctx, bin, "", "open", "--path", proj.ManifestPath, "--headless")
	if err != nil {
		return nil, fmt.Errorf("open .eprj3: %w", err)
	}
	var openVal struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(openEnv.Value, &openVal); err != nil || openVal.SessionID == "" {
		return nil, fmt.Errorf("parse open sessionId: %s", string(openEnv.Value))
	}
	sid := openVal.SessionID
	timings["openMs"] = float64(time.Since(tOpen).Milliseconds())

	// Always clean up the headless session on exit.
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer closeCancel()
		_, _ = runCLI(closeCtx, bin, "", "session", "close", "--session", sid, "--destroy")
	}()

	// 2. Wait for headless project hydration, switch to target schematic page, and capture live scene
	tCap := time.Now()
	capCode := fmt.Sprintf(`let pages = [];
for (let i = 0; i < 40; i++) {
  const sp = (await eda.dmt_Schematic.getAllSchematicPagesInfo()) || [];
  if (sp.length) { pages = sp; break; }
  const si = (await eda.dmt_Schematic.getAllSchematicsInfo()) || [];
  for (const s of si) {
    if (Array.isArray(s.page)) pages.push(...s.page);
  }
  if (pages.length) break;
  await new Promise(r => setTimeout(r, 350));
}
if (!pages.length) throw new Error('no schematic pages hydrated in .eprj3 project after waiting');
const wanted = %s;
let target = pages[0];
if (wanted) {
  const found = pages.find(p => String(p.name || '').toLowerCase() === wanted.toLowerCase() || String(p.uuid || '') === wanted);
  if (!found) throw new Error('page not found: ' + wanted + ' (available: ' + pages.map(p => p.name).join(', ') + ')');
  target = found;
}
await eda.dmt_EditorControl.openDocument(target.uuid);
await new Promise(r => setTimeout(r, 800));
const __schRoot = {};
((globalThis, window) => {
%s
})(__schRoot, __schRoot);
const captured = await __schRoot.SchLayoutCapture.captureActiveSheetScene(eda);
return { pageName: target.name || 'P1', pageUuid: target.uuid, scene: captured.scene };
`, mustJSON(opts.Page), captureJS)

	capEnv, err := runCLI(ctx, bin, capCode, "invoke", "--session", sid, "--code-file", "-")
	if err != nil {
		return nil, fmt.Errorf("capture live schematic: %w", err)
	}
	var capVal struct {
		PageName string          `json:"pageName"`
		PageUUID string          `json:"pageUuid"`
		Scene    json.RawMessage `json:"scene"`
	}
	if err := json.Unmarshal(capEnv.Value, &capVal); err != nil {
		return nil, fmt.Errorf("parse captured scene: %w", err)
	}
	timings["captureMs"] = float64(time.Since(tCap).Milliseconds())

	if opts.SceneOut != "" {
		if err := os.MkdirAll(filepath.Dir(opts.SceneOut), 0o755); err == nil {
			var pretty bytes.Buffer
			if json.Indent(&pretty, capVal.Scene, "", "  ") == nil {
				_ = os.WriteFile(opts.SceneOut, pretty.Bytes(), 0o644)
			} else {
				_ = os.WriteFile(opts.SceneOut, capVal.Scene, 0o644)
			}
		}
	}

	// 3. Run deterministic Pure Go layout solver
	tPlan := time.Now()
	planOpts := layout.DefaultPlanOptions()
	if strings.TrimSpace(opts.Template) != "" {
		planOpts.Template = opts.Template
	}
	planOpts.IncludeSVG = opts.DiffSVGOut != "" || opts.AfterSVGOut != ""
	planOpts.IncludeExec = true

	resp, err := layout.PlanBytes(capVal.Scene, planOpts)
	if err != nil {
		return nil, fmt.Errorf("plan schematic: %w", err)
	}
	timings["planMs"] = float64(time.Since(tPlan).Milliseconds())

	if opts.DiffSVGOut != "" && resp.SVGDiff != "" {
		_ = os.MkdirAll(filepath.Dir(opts.DiffSVGOut), 0o755)
		if err := os.WriteFile(opts.DiffSVGOut, []byte(resp.SVGDiff), 0o644); err != nil {
			return nil, fmt.Errorf("write diff svg: %w", err)
		}
	}
	if opts.AfterSVGOut != "" && resp.SVGAfter != "" {
		_ = os.MkdirAll(filepath.Dir(opts.AfterSVGOut), 0o755)
		if err := os.WriteFile(opts.AfterSVGOut, []byte(resp.SVGAfter), 0o644); err != nil {
			return nil, fmt.Errorf("write after svg: %w", err)
		}
	}

	res := &RunResult{
		Schema:       "schlayout.eprj3-run/v1",
		Project:      proj,
		EdaBinary:    bin,
		Page:         capVal.PageName,
		PageUUID:     capVal.PageUUID,
		Template:     resp.Template,
		Summary:      resp.Summary,
		ApplyRefusal: resp.Plan.ApplyRefusal,
		TimingMs:     timings,
		PlanResp:     resp,
	}

	// Optional Before PNG export from live EasyEDA renderer
	if opts.BeforePNGOut != "" {
		_ = exportLivePNG(ctx, bin, sid, opts.BeforePNGOut)
	}

	// 4. Optional live canvas apply + netlist equivalence verification + save/rollback
	if opts.Apply {
		if !resp.Summary.ApplyReady {
			return res, fmt.Errorf("plan is not applyReady (verdict=%s, refusal=%q) — refusing to mutate .eprj3 canvas",
				resp.Summary.Verdict, resp.Plan.ApplyRefusal)
		}
		tApply := time.Now()
		// Strip heavy SVGs before passing planResponse into JS eval.
		slim := *resp
		slim.SVGBefore, slim.SVGAfter, slim.SVGDiff = "", "", ""
		planJSON, err := json.Marshal(slim)
		if err != nil {
			return res, fmt.Errorf("marshal plan for apply: %w", err)
		}

		applyCode := fmt.Sprintf(`const __schRoot = {};
((globalThis, window) => {
%s
%s
})(__schRoot, __schRoot);
const planResp = %s;
const applied = await __schRoot.SchLayoutApply.applyPlanToCanvas(eda, planResp, {
  drawFrames: %t,
  autoRollbackOnMismatch: true
});
let rollbackRes = null;
let saved = false;
const doRollback = %t;
if (doRollback && applied.snapshot && !applied.rolledBack) {
  rollbackRes = await __schRoot.SchLayoutApply.rollbackDocument(eda, applied.snapshot);
} else if (applied.ok && !applied.rolledBack && eda.sch_Document && typeof eda.sch_Document.save === 'function') {
  await eda.sch_Document.save();
  saved = true;
}
return {
  ok: !!applied.ok,
  rotationNegated: !!applied.rotationNegated,
  wiresDeleted: applied.wiresDeleted || 0,
  markersDeleted: applied.markersDeleted || 0,
  movedCount: applied.movedCount || 0,
  stubsCreated: applied.stubsCreated || 0,
  directWiresCreated: applied.directWiresCreated || 0,
  framesCreated: applied.framesCreated || 0,
  netlistEquivalent: !!(applied.netlistDiff && applied.netlistDiff.equivalent),
  netlistDiff: applied.netlistDiff || null,
  rolledBack: !!(applied.rolledBack || rollbackRes),
  rollbackOk: rollbackRes ? !!rollbackRes.ok : false,
  rollbackNetlistEquivalent: rollbackRes && rollbackRes.netlistDiff ? !!rollbackRes.netlistDiff.equivalent : false,
  saved,
  errors: applied.errors || []
};
`, captureJS, applyJS, string(planJSON), opts.DrawFrames, opts.Rollback)

		appEnv, err := runCLI(ctx, bin, applyCode, "invoke", "--session", sid, "--code-file", "-")
		if err != nil {
			return res, fmt.Errorf("apply plan to .eprj3 canvas: %w", err)
		}
		var ar ApplyReport
		if err := json.Unmarshal(appEnv.Value, &ar); err != nil {
			return res, fmt.Errorf("parse apply report: %w", err)
		}
		timings["applyMs"] = float64(time.Since(tApply).Milliseconds())
		res.Apply = &ar

		if opts.AfterPNGOut != "" {
			_ = exportLivePNG(ctx, bin, sid, opts.AfterPNGOut)
		}
		if !ar.OK || !ar.NetlistEquivalent {
			return res, fmt.Errorf("apply verification failed (ok=%v, netlistEquivalent=%v, errors=%v)", ar.OK, ar.NetlistEquivalent, ar.Errors)
		}
	}

	timings["totalMs"] = float64(time.Since(t0).Milliseconds())
	return res, nil
}

func exportLivePNG(ctx context.Context, bin, sid, dst string) error {
	code := `if (!eda.sch_ManufactureData || typeof eda.sch_ManufactureData.getImageFile !== 'function') return { ok: false };
const file = await eda.sch_ManufactureData.getImageFile('sch_export.png', true, 'png');
if (!file) return { ok: false };
const buf = await file.arrayBuffer();
const bytes = new Uint8Array(buf);
let binStr = '';
for (let i = 0; i < bytes.length; i += 0x8000) {
  binStr += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
}
return { ok: true, base64: btoa(binStr) };
`
	env, err := runCLI(ctx, bin, code, "invoke", "--session", sid, "--code-file", "-")
	if err != nil {
		return err
	}
	var out struct {
		OK     bool   `json:"ok"`
		Base64 string `json:"base64"`
	}
	if err := json.Unmarshal(env.Value, &out); err != nil || !out.OK || out.Base64 == "" {
		return errors.New("png export unavailable")
	}
	raw, err := base64.StdEncoding.DecodeString(out.Base64)
	if err != nil {
		return err
	}
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	return os.WriteFile(dst, raw, 0o644)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
