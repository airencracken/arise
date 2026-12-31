package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRescueUnavailableDatabaseKeepsPortageEvidence(t *testing.T) {
	for _, layout := range []string{"missing", "file", "escaping-parent", "empty"} {
		t.Run(layout, func(t *testing.T) {
			root := t.TempDir()
			db := filepath.Join(root, "var/db/pkg")
			cache := filepath.Join(root, "var/cache/edb")
			if err := os.MkdirAll(cache, 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(cache, "mtimedb")
			const queue = `{"resume":{"myopts":{"private":"secret"},"mergelist":[["ebuild","/","dev-lang/python-3.14","merge"]]}}`
			if err := os.WriteFile(path, []byte(queue), 0600); err != nil {
				t.Fatal(err)
			}
			switch layout {
			case "empty":
				if err := os.MkdirAll(db, 0755); err != nil {
					t.Fatal(err)
				}
			case "file":
				if err := os.MkdirAll(filepath.Dir(db), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(db, []byte("precious"), 0644); err != nil {
					t.Fatal(err)
				}
			case "escaping-parent":
				outside := t.TempDir()
				if err := os.MkdirAll(filepath.Join(outside, "pkg", "cat", "unexpected-1"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Dir(db)); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			if code := runRescueDoctor(&out, root, db, true); code != 1 {
				t.Fatalf("exit %d", code)
			}
			var report rescueReport
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatalf("%v: %s", err, &out)
			}
			if report.Schema != 1 || report.Records != 0 || report.DependenciesChecked || len(report.Findings) != 2 || report.Findings[0].Subject != db || report.Findings[0].Area != "vdb" || report.Findings[1].Area != "portage" || strings.Contains(out.String(), "secret") {
				t.Fatal(&out)
			}
			out.Reset()
			if runRescueDoctor(&out, root, db, false) != 1 || !strings.Contains(out.String(), "arise doctor portage") || strings.Contains(out.String(), "rescue plan") {
				t.Fatal(&out)
			}
			if raw, err := os.ReadFile(path); err != nil || string(raw) != queue {
				t.Fatal("changed saved Portage state")
			}
			if layout == "missing" {
				if _, err := os.Stat(db); !os.IsNotExist(err) {
					t.Fatalf("created database: %v", err)
				}
			}
		})
	}
}

func TestMissingDetachedRootHasActionableReport(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	var buf bytes.Buffer
	code := runRescueDoctor(&buf, root, filepath.Join(root, "var/db/pkg"), true)
	var report rescueReport
	if code != 1 || json.Unmarshal(buf.Bytes(), &report) != nil || report.DependenciesChecked || len(report.Findings) != 1 || !strings.Contains(report.Findings[0].Problem, "mount") || !strings.Contains(report.Findings[0].Next, "EROOT") {
		t.Fatal(code, buf.String())
	}
	if report.ERoot != root || report.VDBPath != filepath.Join(root, "var/db/pkg") {
		t.Fatal(buf.String())
	}
	buf.Reset()
	if runRescueDoctor(&buf, root, filepath.Join(root, "var/db/pkg"), false) != 1 || !strings.Contains(buf.String(), "Start with arise info --value EROOT VDB_PATH") {
		t.Fatal(buf.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("diagnosis created the missing target")
	}
}
