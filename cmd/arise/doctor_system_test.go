package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/gentooling/readiness"
)

func TestSystemReportUsesTarget(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	t.Setenv("EPREFIX", "")
	if err := os.Mkdir(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc/resolv.conf"), []byte("nameserver 127.0.0.53\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, area := range []string{"network", "graphics", "session"} {
		var js, human bytes.Buffer
		if err := writeSystemReport(&js, area, true); err != nil {
			t.Fatal(err)
		}
		if err := writeSystemReport(&human, area, false); err != nil {
			t.Fatal(err)
		}
		var r readiness.Report
		if err := json.Unmarshal(js.Bytes(), &r); err != nil || r.Scope != area || r.Target != root || len(r.Checks) == 0 || r.Text() != human.String() {
			t.Fatal(err, js.String(), human.String())
		}
		if area == "network" && !strings.Contains(human.String(), "Only loopback") {
			t.Fatal(human.String())
		}
	}
	t.Setenv("EPREFIX", "/opt/prefix")
	if _, err := systemReport("network"); err == nil {
		t.Fatal("Prefix scope lost")
	}
}
