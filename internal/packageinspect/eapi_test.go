package packageinspect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/gentooling"
)

func TestPMSInspectEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			snapshot, _ := inspectFixture(t)
			snapshot.Installed.Packages[0].EAPI = "0" + api
			snapshot.Installed.Packages[1].EAPI = api
			snapshot.Candidates.Candidates[0].EAPI = "0" + api
			opts := Options{Query: "sys-fs/zfs-kmod"}
			report, err := Build(t.Context(), snapshot, opts)
			if err != nil || len(report.Installed) != 1 || len(report.Modules) != 1 || len(report.Candidates) != 0 || len(report.RequiredBy) != 0 || len(report.Diagnostics) != 1 {
				t.Errorf("unsupported candidate and consumer: installed %d modules %d candidates %d required by %v diagnostics %v: %v", len(report.Installed), len(report.Modules), len(report.Candidates), report.RequiredBy, report.Diagnostics, err)
			}
			snapshot.Installed.Packages[1].EAPI = api + " "
			report, err = Build(t.Context(), snapshot, opts)
			if !IsNotFound(err) || len(report.Modules) != 0 || len(report.Installed) != 0 || len(report.Diagnostics) != 2 {
				t.Errorf("unsupported installed package: %d modules, %d installed, %v: %v", len(report.Modules), len(report.Installed), report.Diagnostics, err)
			}
			if _, err := Build(t.Context(), snapshot, Options{Query: opts.Query, Strict: true}); err == nil || IsNotFound(err) {
				t.Error("strict inspection ignored an unsupported package")
			}
			limited, err := Build(t.Context(), snapshot, Options{Query: "=sys-fs/zfs-kmod-2.3:0::gentoo"})
			if !IsNotFound(err) || len(limited.Diagnostics) != 2 {
				t.Errorf("qualified diagnostic: %v %v", limited.Diagnostics, err)
			}
			if len(snapshot.Installed.Packages) != 2 || snapshot.Installed.Packages[0].EAPI != "0"+api {
				t.Error("changed caller's snapshot")
			}
		})
	}
}

func TestPMSInspectCache(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			snapshot, repo := inspectFixture(t)
			c := &snapshot.Candidates.Candidates[0]
			c.EAPI = api
			c.Inherited = []string{"example"}
			class := filepath.Join(repo.Location, "eclass", "example.eclass")
			if err := os.MkdirAll(filepath.Dir(class), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(class, []byte("# example"), 0644); err != nil {
				t.Fatal(err)
			}
			c.MetadataPath = filepath.Join(repo.Location, "metadata", "md5-cache", c.ID.CPV())
			if err := os.MkdirAll(filepath.Dir(c.MetadataPath), 0755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(repo.Location, c.ID.CP(), c.ID.Name+"-"+c.ID.Version+".ebuild")
			for _, kind := range []string{"valid", "header", "digest", "duplicate", "replaced", "removed", "stale-eclass"} {
				t.Run(kind, func(t *testing.T) {
					source := "EAPI=" + api + "\ninherit example\n"
					if kind == "header" {
						source = "EAPI=0" + api + "\n"
					}
					if err := os.WriteFile(path, []byte(source), 0644); err != nil {
						t.Fatal(err)
					}
					raw := "EAPI=" + api + "\nSLOT=" + c.ID.Slot + "\nKEYWORDS=~amd64\nIUSE=+modules\nRDEPEND=sys-kernel/gentoo-kernel\n_md5_=" + metadata.SourceDigest([]byte(source)) + "\n"
					raw += "_eclasses_=example\t" + metadata.SourceDigest([]byte("# example")) + "\n"
					switch kind {
					case "stale-eclass":
						if err := os.WriteFile(class, []byte("# changed"), 0644); err != nil {
							t.Fatal(err)
						}
					case "digest":
						raw = strings.Replace(raw, "_md5_=", "_md5_=bad", 1)
					case "duplicate":
						raw = "EAPI=10\n" + raw
					case "replaced":
						raw = strings.Replace(raw, "gentoo-kernel", "other", 1)
					case "removed":
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.WriteFile(c.MetadataPath, []byte(raw), 0644); err != nil {
						t.Fatal(err)
					}
					if _, err := Build(t.Context(), snapshot, Options{Query: c.ID.CP(), Strict: true}); (err == nil) != (kind == "valid") {
						t.Errorf("strict result: %v", err)
					}
					report, err := Build(t.Context(), snapshot, Options{Query: c.ID.CP()})
					if err != nil || len(report.Installed) != 1 || (len(report.Candidates) == 1) != (kind == "valid") || (len(report.Diagnostics) == 0) != (kind == "valid") {
						t.Errorf("candidates %d diagnostics %v: %v", len(report.Candidates), report.Diagnostics, err)
					}
				})
			}
		})
	}
}

func TestInspectionCandidateSelection(t *testing.T) {
	for _, tc := range []struct{ query, category, pkg string }{
		{"=sys-libs/zlib-1.3.1-r1:0::gentoo", "sys-libs", "zlib"},
		{"pkg-", "", "pkg-"},
		{"cat/pkg-", "cat", "pkg-"},
		{"cat/foo-1extra", "cat", "foo-1extra"},
	} {
		opts, err := CandidateOptions(tc.query, gentooling.AllowPartial)
		if err != nil || opts.Category != tc.category || opts.Package != tc.pkg || opts.AcceptEAPI == nil || opts.AcceptEAPI("09") || !opts.AcceptEAPI("9") {
			t.Errorf("%q: %+v %v", tc.query, opts, err)
		}
		strict, err := CandidateOptions(tc.query, gentooling.RequireComplete)
		if err != nil || strict.Category != "" || strict.Package != "" || strict.AcceptEAPI == nil || strict.AcceptEAPI("09") {
			t.Errorf("strict %q: %+v %v", tc.query, strict, err)
		}
	}
	if _, err := CandidateOptions("../pkg", gentooling.AllowPartial); err == nil {
		t.Error("accepted invalid query")
	}
}

// A Python eclass and its ebuild can both declare test. Report one
// decision and preserve an explicit default across bare declarations.
func TestPMSInspectIUSE(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				raw     string
				enabled bool
			}{{"test test", false}, {"+test test", true}, {"test +test", true}, {"+test -test", false}, {"-test +test", true}} {
				snapshot, _ := inspectFixture(t)
				c := &snapshot.Candidates.Candidates[0]
				c.EAPI = api
				c.DeclaredUse = nil
				for _, raw := range strings.Fields(tc.raw) {
					d := gentooling.UseDeclaration{Name: "test"}
					switch raw[0] {
					case '+':
						d.Default = gentooling.UseDefaultEnabled
					case '-':
						d.Default = gentooling.UseDefaultDisabled
					}
					c.DeclaredUse = append(c.DeclaredUse, d)
				}
				report, err := Build(t.Context(), snapshot, Options{Query: c.ID.Name})
				if err != nil || len(report.Candidates) != 1 {
					t.Fatalf("IUSE %q: %v %v", tc.raw, report.Diagnostics, err)
				}
				use := report.Candidates[0].Use
				d, ok := use.Decision("test")
				if !ok || len(use.Decisions) != 1 || d.Enabled != tc.enabled {
					t.Errorf("IUSE %q: %+v", tc.raw, use)
				}
			}
		})
	}
}
