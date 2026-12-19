package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
)

// The fixture contains only CPVs and elapsed seconds, newest first. Invent
// timestamps and a root for replay without inferring how a package was built.
func replayMergeTimings(t *testing.T, now time.Time) string {
	t.Helper()
	data, err := os.ReadFile("testdata/merge-timings.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct {
		CPV     string `json:"cpv"`
		Seconds int64  `json:"duration_seconds"`
	}
	if err := json.Unmarshal(data, &samples); err != nil {
		t.Fatal(err)
	}
	root := commandRootPath("/")
	var log strings.Builder
	start := now.Add(-24 * time.Hour).Unix()
	for i := len(samples) - 1; i >= 0; i-- {
		s := samples[i]
		fmt.Fprintf(&log, "%d: >>> emerge (1 of 1) %s to %s\n", start, s.CPV, root)
		start += s.Seconds
		fmt.Fprintf(&log, "%d: ::: completed emerge (1 of 1) %s to %s\n", start, s.CPV, root)
		start++
	}
	file := filepath.Join(t.TempDir(), "emerge.log")
	if err := os.WriteFile(file, []byte(log.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAuditMergeTimings(t *testing.T) {
	db := cleanupFixture(t)
	now := time.Now()
	log := replayMergeTimings(t, now)
	old := *binpkgDir
	*binpkgDir = t.TempDir()
	t.Cleanup(func() { *binpkgDir = old })
	if err := os.WriteFile(*worldFile, []byte("llvm-core/clang\nwww-client/firefox\nsys-process/htop\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// The world total includes historical versions for a single slot.
	// Rebuild estimates prefer the exact installed version in both audits.
	type expected struct {
		slot    string
		total   int64
		median  float64
		samples int
	}
	want := map[string]expected{
		"llvm-core/clang-21.1.8":     {"21", 5155, 5155, 1},
		"llvm-core/clang-22.1.8":     {"22", 17612, 3202, 5},
		"llvm-core/clang-23.1.6-r1":  {"23", 3333, 3333, 1},
		"www-client/firefox-153.6.0": {"0", 14486, 3921, 1},
		"sys-process/htop-3.5.3":     {"0", 51, 20, 1},
	}
	for cpv, w := range want {
		dir := filepath.Join(db, cpv)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		cat, pf, _ := strings.Cut(cpv, "/")
		meta := map[string][]byte{"CATEGORY": []byte(cat), "PF": []byte(pf), "SLOT": []byte(w.slot), "EAPI": []byte("8"), "repository": []byte("gentoo")}
		for k, value := range meta {
			if err := os.WriteFile(filepath.Join(dir, k), value, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "CONTENTS"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(*binpkgDir, cpv+".gpkg.tar")
		if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: pf, ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"world", "binary"} {
		t.Run(mode, func(t *testing.T) {
			var out, stderr bytes.Buffer
			args := []string{"--log", log, "--json", "--binaries"}
			var code int
			if mode == "world" {
				code = runWorldAudit(t.Context(), append(args, "--sort", "rebuild"), &out, &stderr, now)
			} else {
				code = runBinaryAudit(t.Context(), append(args, "clang", "firefox", "htop"), &out, &stderr)
			}
			var r worldAuditReport
			if err := json.Unmarshal(out.Bytes(), &r); code != 0 || err != nil || len(r.Rows) != len(want) {
				t.Fatalf("exit %d, %v: %s %s", code, err, stderr.String(), out.String())
			}
			if mode == "world" && (r.Rows[0].CPV != "llvm-core/clang-21.1.8" || r.Rows[len(r.Rows)-1].CPV != "sys-process/htop-3.5.3") {
				t.Fatalf("expected ranking by median rebuild time, got %+v", r.Rows)
			}
			seen := map[string]bool{}
			for _, row := range r.Rows {
				w, ok := want[row.CPV]
				if !ok || seen[row.CPV] || len(row.Binaries) != 1 {
					t.Fatalf("unexpected row %+v", row)
				}
				seen[row.CPV] = true
				if mode == "world" && (row.Seconds != w.total || row.Rebuild.Seconds != w.median || row.Compile.Packages != 0) {
					t.Errorf("unexpected world costs %+v", row)
				}
				m := row.Binaries[0].Timing
				if m == nil || m.Merge == nil || m.Merge.Seconds != w.median || m.Merge.Samples != w.samples || m.Merge.Basis != "same version" {
					t.Fatalf("%s: want %v seconds from %d merges, got %s", row.CPV, w.median, w.samples, out.String())
				}
				if m.Compile != 0 || m.SourceSamples != 0 || m.BinarySamples != 0 || m.Saved != nil {
					t.Errorf("%s: inferred unrecorded build information %+v", row.CPV, m)
				}
			}
		})
	}
	t.Run("unseen Firefox version", func(t *testing.T) {
		// Without an exact version, the four Firefox merges give an
		// even-sample median halfway between 3428 and 3713 seconds.
		before := filepath.Join(db, "www-client/firefox-153.6.0")
		after := filepath.Join(db, "www-client/firefox-153.9.0")
		if err := os.Rename(before, after); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(after, "PF"), []byte("firefox-153.9.0"), 0600); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		args := []string{"--log", log, "--json", "--sort", "rebuild", "firefox"}
		code := runWorldAudit(t.Context(), args, &out, &stderr, now)
		var r worldAuditReport
		if err := json.Unmarshal(out.Bytes(), &r); code != 0 || err != nil || len(r.Rows) != 1 || r.Rows[0].Rebuild.Seconds != 3570.5 {
			t.Fatalf("exit %d, %v: %s %s", code, err, stderr.String(), out.String())
		}
	})
}
