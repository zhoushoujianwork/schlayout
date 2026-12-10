package eprj3_test

import (
	"path/filepath"
	"testing"

	"github.com/zhoushoujianwork/schlayout/pkg/eprj3"
)

func TestInspectSampleEprj3FolderAndManifest(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "ceshi-cli-probe")
	info, err := eprj3.Inspect(dir)
	if err != nil {
		t.Fatalf("Inspect(dir) failed: %v", err)
	}
	if info.Name != "ceshi-cli-probe" || info.Format != "folder" {
		t.Fatalf("unexpected project header: %+v", info)
	}
	if len(info.Pages) != 1 {
		t.Fatalf("expected 1 schematic page, got %d", len(info.Pages))
	}
	p := info.Pages[0]
	if p.Schematic != "Schematic1" || p.Page != "P1" || p.DocUUID == "" {
		t.Fatalf("unexpected page info: %+v", p)
	}
	if p.ComponentCount != 2 || p.WireCount != 2 || p.SymbolCount < 2 {
		t.Fatalf("unexpected counts (should ignore tombstoned wire): %+v", p)
	}
	if len(p.Designators) != 1 || p.Designators[0] != "R1" {
		t.Fatalf("expected designators [R1], got %v", p.Designators)
	}

	// Passing the .eprj3 manifest path directly must produce the identical result.
	manifest := filepath.Join(dir, "ceshi-cli-probe.eprj3")
	info2, err := eprj3.Inspect(manifest)
	if err != nil {
		t.Fatalf("Inspect(manifest) failed: %v", err)
	}
	if info2.Name != info.Name || len(info2.Pages) != len(info.Pages) {
		t.Fatalf("manifest inspect mismatch: %+v vs %+v", info2, info)
	}
}
