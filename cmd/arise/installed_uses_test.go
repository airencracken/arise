package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
)

func TestPMSInstalledDescriptions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"annotate", "missing", "fallback", "orphan", "ambiguous"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				parent, overlay, vdb := infoFixture(t, api)
				old := *verbose
				t.Cleanup(func() { *verbose = old })
				*verbose = true
				writeInfoAsset(t, filepath.Join(parent, "profiles/use.desc"), "ssl - global TLS\nX - display server\n")
				writeInfoAsset(t, filepath.Join(overlay, "profiles/use.local.desc"), "cat/tool:ssl - tool TLS\ncat/old:ssl - wrong package\n")
				pkg := filepath.Join(vdb, "cat/tool-1")
				writeInfoAsset(t, filepath.Join(pkg, "repository"), "overlay\n")
				writeInfoAsset(t, filepath.Join(pkg, "USE"), "ssl implicit\n")
				writeInfoAsset(t, filepath.Join(pkg, "IUSE"), "+X -ssl unknown\n")
				dbPath := filepath.Join(t.TempDir(), "index")
				run := func() int { return runInstalledUses([]string{"cat/tool:0"}, dbPath, vdb) }
				switch mode {
				case "annotate":
					out, code := captureInfoOutput(t, run)
					if code != 0 || !strings.Contains(out, "+ssl") || !strings.Contains(out, "tool TLS") || !strings.Contains(out, "-X") || !strings.Contains(out, "display server") || !strings.Contains(out, "+implicit") || strings.Contains(out, "wrong package") {
						t.Errorf("exit %d %q", code, out)
					}
					*verbose = false
					out, code = captureInfoOutput(t, run)
					if code != 0 || out != "IUSE: +X -ssl unknown\nActive: ssl implicit\n" {
						t.Errorf("default output changed: %d %q", code, out)
					}
					*verbose = true
				case "missing":
					if err := os.Remove(filepath.Join(pkg, "USE")); err != nil {
						t.Fatal(err)
					}
				case "orphan":
					writeInfoAsset(t, filepath.Join(pkg, "repository"), "gone\n")
				case "fallback", "ambiguous":
					if err := os.Remove(filepath.Join(pkg, "IUSE")); err != nil {
						t.Fatal(err)
					}
					if mode == "ambiguous" {
						if err := os.Remove(filepath.Join(pkg, "repository")); err != nil {
							t.Fatal(err)
						}
					}
					db, err := ingest.OpenDB(dbPath)
					if err != nil {
						t.Fatal(err)
					}
					records := make(chan *metadata.PackageMetadata, 2)
					for i, repo := range []string{"overlay", "gentoo"} {
						records <- &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: "1", SLOT: "0", EAPI: api, Repository: repo, RepositoryPriority: i, IUSE: []string{"ssl correct", "ssl wrong"}[i]}
					}
					close(records)
					if _, err := ingest.Ingest(db, records); err != nil {
						t.Fatal(err)
					}
					if err := db.Close(); err != nil {
						t.Fatal(err)
					}
					*verbose = false
					out, code := captureInfoOutput(t, run)
					if code != 0 || strings.Contains(out, "wrong") || strings.Contains(out, "correct") != (mode == "fallback") {
						t.Errorf("wrong repository, exit %d %q", code, out)
					}
					*verbose = true
				}
				*jsonOutput = true
				row := machineRows(t, "installed", "uses", 0, run)[0]
				if row["cpv"] != "cat/tool-1" || row["iuse_from_index"] != (mode == "fallback") {
					t.Fatalf("identity or source %v", row)
				}
				flags := map[string]map[string]any{}
				for _, raw := range row["flags"].([]any) {
					f := raw.(map[string]any)
					flags[f["name"].(string)] = f
				}
				if mode == "missing" {
					if flags["ssl"]["enabled"] != nil || row["use_recorded"] != false {
						t.Errorf("missing USE interpreted as disabled %v", row)
					}
				} else if flags["ssl"]["enabled"] != true || flags["implicit"]["enabled"] != true {
					t.Errorf("installed flags %v", row)
				}
				if mode == "orphan" || mode == "ambiguous" {
					if flags["ssl"]["description"] != nil || row["description_error"] == nil {
						t.Errorf("unavailable repository %v", row)
					}
				} else if flags["ssl"]["description"] != "tool TLS" || flags["ssl"]["line"] != float64(1) {
					t.Errorf("flag provenance %v", row)
				}
				if mode == "annotate" && (flags["unknown"]["description"] != nil || flags["X"]["enabled"] != false || flags["X"]["description"] != "display server") {
					t.Errorf("unknown or inactive flag %v", row)
				}
			})
		}
	}
}

// The repository is configured but its mount is missing. Falling back to
// the master here would silently give the wrong package-specific meaning.
func TestInstalledUsesMissingMount(t *testing.T) {
	parent, overlay, vdb := infoFixture(t, "8")
	old := *verbose
	t.Cleanup(func() { *verbose = old })
	*verbose, *jsonOutput = true, true
	writeInfoAsset(t, filepath.Join(parent, "profiles/use.desc"), "ssl - parent TLS\n")
	pkg := filepath.Join(vdb, "cat/tool-1")
	writeInfoAsset(t, filepath.Join(pkg, "repository"), "overlay\n")
	writeInfoAsset(t, filepath.Join(pkg, "USE"), "ssl\n")
	writeInfoAsset(t, filepath.Join(pkg, "IUSE"), "ssl\n")
	if err := os.Rename(overlay, overlay+".offline"); err != nil {
		t.Fatal(err)
	}
	row := machineRows(t, "installed", "uses", 0, func() int {
		return runInstalledUses([]string{"cat/tool:0"}, "", vdb)
	})[0]
	flags := row["flags"].([]any)
	if len(flags) != 1 {
		t.Fatalf("unexpected installed flags %v", row)
	}
	flag := flags[0].(map[string]any)
	message, _ := row["description_error"].(string)
	if !strings.Contains(message, overlay) || flag["enabled"] != true || flag["description"] != nil {
		t.Errorf("expected installed state and missing mount diagnostic, got %v", row)
	}
}
