package lcedacli

import (
	"os"
	"strings"
	"testing"
)

func TestEmbeddedScriptsPresent(t *testing.T) {
	if !strings.Contains(captureJS, "captureActiveSheetScene") {
		t.Fatal("embedded capture.js missing captureActiveSheetScene")
	}
	if !strings.Contains(applyJS, "applyPlanToCanvas") || !strings.Contains(applyJS, "rollbackDocument") {
		t.Fatal("embedded apply.js missing applyPlanToCanvas/rollbackDocument")
	}
}

func TestCleanEnvStripsElectronRunAsNode(t *testing.T) {
	orig, had := os.LookupEnv("ELECTRON_RUN_AS_NODE")
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("ELECTRON_RUN_AS_NODE", orig)
		} else {
			_ = os.Unsetenv("ELECTRON_RUN_AS_NODE")
		}
	})
	_ = os.Setenv("ELECTRON_RUN_AS_NODE", "1")
	for _, kv := range cleanEnv() {
		if strings.HasPrefix(kv, "ELECTRON_RUN_AS_NODE=") {
			t.Fatalf("cleanEnv did not strip ELECTRON_RUN_AS_NODE: %q", kv)
		}
	}
}

func TestFindBinaryMissingExplicitFails(t *testing.T) {
	if _, err := FindBinary("/nonexistent/lceda-pro-binary"); err == nil {
		t.Fatal("expected error for nonexistent explicit --eda-bin")
	}
}
