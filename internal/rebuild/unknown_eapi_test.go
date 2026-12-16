package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSPredecessorEAPI(t *testing.T) {
	cfg, _ := prefixFixture(t)
	old := filepath.Join(cfg.VdbDir, "app-misc", "probe-1")
	if err := os.MkdirAll(old, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "EAPI"), []byte("future\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// SLOT, stored ebuild and lifecycle data must never be consulted.
	_, selectErr := findInstalledReplacement(cfg.VdbDir, "app-misc", "probe", "2", "0", false)
	_, hookErr := OpenInstalledLifecycle(old, &cfg)
	for _, err := range []error{selectErr, hookErr, (&binaryPredecessor{path: old}).inspect(true)} {
		if err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
			t.Errorf("expected unknown predecessor refusal, got %v", err)
		}
	}
}
