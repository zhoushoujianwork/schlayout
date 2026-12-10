// Package mcp provides a zero-dependency Pure Go stdio Model Context Protocol
// (JSON-RPC 2.0) server exposing SchLayout's deterministic schematic layout
// solver and official .eprj3 / LCEDA-Pro CLI runner to AI coding & EDA agents.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/zhoushoujianwork/schlayout/pkg/eprj3"
	"github.com/zhoushoujianwork/schlayout/pkg/layout"
	"github.com/zhoushoujianwork/schlayout/pkg/lcedacli"
)

const ProtocolVersion = "2024-11-05"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server serves MCP JSON-RPC 2.0 requests over newline-delimited stdio.
type Server struct {
	Version string
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from r and writes responses to w.
func (s *Server) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	enc := json.NewEncoder(w)

	for sc.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: nil, Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}})
			continue
		}
		// Notifications have no id and expect no response.
		if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
			continue
		}
		resp := s.Handle(ctx, req)
		if req.ID != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// Handle dispatches a single MCP JSON-RPC 2.0 request.
func (s *Server) Handle(ctx context.Context, req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		ver := s.Version
		if ver == "" {
			ver = "0.6.0"
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "schlayout",
					"version": ver,
				},
			},
		}
	case "ping":
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": toolDefinitions(),
			},
		}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}}
		}
		out, isErr := s.callTool(ctx, p.Name, p.Arguments)
		b, _ := json.MarshalIndent(out, "", "  ")
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(b)},
				},
				"isError": isErr,
			},
		}
	default:
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method %q not found", req.Method)},
		}
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "schlayout_templates",
			"description": "List all 4 built-in declarative schematic layout templates (schlayout.template/v1): modular-decoupled, direct-wire-local, compact-mixed, and single-function-page.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "schlayout_inspect_eprj3",
			"description": "Inspect an EasyEDA Pro .eprj3 folder project directly from disk without requiring EasyEDA to be running. Returns project metadata, schematic pages, live component/wire counts, and designators.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"eprj3Path": map[string]any{"type": "string", "description": "Path to .eprj3 project directory or <name>.eprj3 manifest file."},
				},
				"required": []string{"eprj3Path"},
			},
		},
		{
			"name":        "schlayout_plan_scene",
			"description": "Run the deterministic two-phase schematic layout engine on an easyeda.sch.scene/v1 JSON file using one of the 4 built-in templates. Returns summary metrics, zone placements, direct/preserved wire routes, and applyReady verdict.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scenePath": map[string]any{"type": "string", "description": "Path to easyeda.sch.scene/v1 JSON file."},
					"template":  map[string]any{"type": "string", "description": "Template ID: modular-decoupled | direct-wire-local | compact-mixed | single-function-page."},
				},
				"required": []string{"scenePath"},
			},
		},
		{
			"name":        "schlayout_run_eprj3",
			"description": "Drive official EasyEDA Pro CLI (LCEDA-Pro --headless) against a real .eprj3 project: capture live schematic -> deterministic layout plan -> optional canvas apply with netlist equivalence diff and rollback/save.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"eprj3Path":  map[string]any{"type": "string", "description": "Path to .eprj3 project directory or manifest file."},
					"page":       map[string]any{"type": "string", "description": "Optional schematic page title (defaults to first page)."},
					"template":   map[string]any{"type": "string", "description": "Template ID (default: modular-decoupled)."},
					"apply":      map[string]any{"type": "boolean", "description": "Write planned layout to canvas with netlist equivalence check."},
					"rollback":   map[string]any{"type": "boolean", "description": "When apply=true, roll back after verifying netlist equivalence (non-destructive verification)."},
					"diffSvgOut": map[string]any{"type": "string", "description": "Optional output path for Before/After comparison SVG."},
				},
				"required": []string{"eprj3Path"},
			},
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, args json.RawMessage) (any, bool) {
	switch name {
	case "schlayout_templates":
		return map[string]any{"templates": layout.BuiltinTemplates()}, false
	case "schlayout_inspect_eprj3":
		var a struct {
			Eprj3Path string `json:"eprj3Path"`
		}
		if err := json.Unmarshal(args, &a); err != nil || strings.TrimSpace(a.Eprj3Path) == "" {
			return map[string]any{"error": "eprj3Path is required"}, true
		}
		info, err := eprj3.Inspect(a.Eprj3Path)
		if err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		return info, false
	case "schlayout_plan_scene":
		var a struct {
			ScenePath string `json:"scenePath"`
			Template  string `json:"template"`
		}
		if err := json.Unmarshal(args, &a); err != nil || strings.TrimSpace(a.ScenePath) == "" {
			return map[string]any{"error": "scenePath is required"}, true
		}
		opts := layout.DefaultPlanOptions()
		if strings.TrimSpace(a.Template) != "" {
			opts.Template = a.Template
		}
		opts.IncludeSVG = false
		resp, err := layout.PlanFile(a.ScenePath, opts)
		if err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		return map[string]any{
			"template":       resp.Template.ID,
			"summary":        resp.Summary,
			"applyRefusal":   resp.Plan.ApplyRefusal,
			"directRoutes":   len(resp.DirectRoutes),
			"report":         layout.FormatReport(resp.Plan),
		}, false
	case "schlayout_run_eprj3":
		var a struct {
			Eprj3Path  string `json:"eprj3Path"`
			Page       string `json:"page"`
			Template   string `json:"template"`
			Apply      bool   `json:"apply"`
			Rollback   bool   `json:"rollback"`
			DiffSVGOut string `json:"diffSvgOut"`
		}
		if err := json.Unmarshal(args, &a); err != nil || strings.TrimSpace(a.Eprj3Path) == "" {
			return map[string]any{"error": "eprj3Path is required"}, true
		}
		res, err := lcedacli.RunEprj3(ctx, lcedacli.RunOptions{
			Eprj3Path:  a.Eprj3Path,
			Page:       a.Page,
			Template:   a.Template,
			Apply:      a.Apply,
			Rollback:   a.Rollback,
			DrawFrames: true,
			DiffSVGOut: a.DiffSVGOut,
		})
		if err != nil {
			return map[string]any{"error": err.Error(), "result": res}, true
		}
		// Keep MCP tool response compact (omit raw full PlanResp).
		compact := *res
		compact.PlanResp = nil
		return compact, false
	default:
		return map[string]any{"error": fmt.Sprintf("unknown tool %q", name)}, true
	}
}
