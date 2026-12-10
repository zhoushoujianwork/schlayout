package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhoushoujianwork/schlayout/pkg/mcp"
)

func TestMCPStdioInitializeListAndCalls(t *testing.T) {
	eprjDir := filepath.Join("..", "..", "testdata", "ceshi-cli-probe")
	scenePath := filepath.Join("..", "..", "testdata", "ceshi_p1_real.scene.json")

	reqs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
		{"jsonrpc": "2.0", "id": 2, "method": "tools/list"},
		{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": map[string]any{
			"name":      "schlayout_templates",
			"arguments": map[string]any{},
		}},
		{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]any{
			"name":      "schlayout_inspect_eprj3",
			"arguments": map[string]any{"eprj3Path": eprjDir},
		}},
		{"jsonrpc": "2.0", "id": 5, "method": "tools/call", "params": map[string]any{
			"name":      "schlayout_plan_scene",
			"arguments": map[string]any{"scenePath": scenePath, "template": "direct-wire-local"},
		}},
	}
	var in bytes.Buffer
	for _, r := range reqs {
		b, _ := json.Marshal(r)
		in.Write(b)
		in.WriteByte('\n')
	}

	var out bytes.Buffer
	srv := &mcp.Server{Version: "0.6.0"}
	if err := srv.ServeStdio(context.Background(), &in, &out); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses (notification skipped), got %d:\n%s", len(lines), out.String())
	}
	// Verify tools/list returned all 4 tools
	if !strings.Contains(lines[1], "schlayout_run_eprj3") || !strings.Contains(lines[1], "schlayout_inspect_eprj3") {
		t.Fatalf("tools/list missing expected tools: %s", lines[1])
	}
	// Verify inspect_eprj3 found ceshi-cli-probe & R1
	if !strings.Contains(lines[3], "ceshi-cli-probe") || !strings.Contains(lines[3], "R1") {
		t.Fatalf("inspect_eprj3 output unexpected: %s", lines[3])
	}
	// Verify plan_scene succeeded with direct-wire-local
	var planRPC struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[4]), &planRPC); err != nil {
		t.Fatalf("unmarshal plan_scene rpc: %v", err)
	}
	if planRPC.Result.IsError || len(planRPC.Result.Content) == 0 {
		t.Fatalf("plan_scene returned error: %s", lines[4])
	}
	txt := planRPC.Result.Content[0].Text
	if !strings.Contains(txt, `"verdict": "pass"`) || !strings.Contains(txt, `"applyReady": true`) {
		t.Fatalf("plan_scene text unexpected: %s", txt)
	}
}
