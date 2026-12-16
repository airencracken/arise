package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/packageinspect"
	"github.com/airencracken/gentooling"
)

func TestPMSMountedRepository(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, mode := range []string{"sibling", "source", "absolute", "cache", "eclass", "categories", "unsupported", "missing-master"} {
				t.Run(mode, func(t *testing.T) {
					base := t.TempDir()
					mount := filepath.Join(base, "target")
					repo := filepath.Join(mount, "repo")
					write := func(p, content string) {
						if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(p, []byte(content), 0600); err != nil {
							t.Fatal(err)
						}
					}
					// Every outside file has the right contents and checksum. A
					// reader that escapes the mount would accept the candidate.
					link := func(name, kind, suffix, body string) {
						p := filepath.Join(repo, name)
						target := filepath.Join(mount, kind)
						if mode == kind || mode == "absolute" && kind == "source" {
							target = filepath.Join(base, kind)
						}
						write(filepath.Join(target, suffix), body)
						if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
							t.Fatal(err)
						}
						if mode != "absolute" || kind != "source" {
							var err error
							target, err = filepath.Rel(filepath.Dir(p), target)
							if err != nil {
								t.Fatal(err)
							}
						}
						if kind == "source" && mode == "sibling" {
							// The kernel follows step before applying "..".
							if err := os.Symlink(target+"/pkg", filepath.Join(repo, "step")); err != nil {
								t.Fatal(err)
							}
							target = "step/.."
						}
						if err := os.Symlink(target, p); err != nil {
							t.Fatal(err)
						}
					}
					level := api
					if mode == "unsupported" {
						level = "future"
					}
					write(filepath.Join(repo, "profiles/eapi"), level+"\n")
					link("profiles/categories", "categories", "", "cat\n")
					source := "EAPI=" + api + "\nSLOT=0\ninherit helper\n"
					link("cat", "source", "pkg/pkg-1.ebuild", source)
					link("eclass/helper.eclass", "eclass", "", "# fixture\n")
					cache := "EAPI=" + api + "\nSLOT=0\n_md5_=" + metadata.SourceDigest([]byte(source)) + "\n_eclasses_=helper\t" + metadata.SourceDigest([]byte("# fixture\n")) + "\n"
					link("metadata/md5-cache", "cache", "cat/pkg-1", cache)
					root, err := os.OpenRoot(mount)
					if err != nil {
						t.Fatal(err)
					}
					defer root.Close()
					s := gentooling.SystemSnapshot{Config: gentooling.EffectiveConfig{Variables: map[string]string{"ARCH": "amd64"}}, Repositories: []gentooling.Repository{{Name: "repo", Location: repo}}}
					if mode == "missing-master" {
						s.Repositories[0].Masters = []string{"absent"}
					}
					opts, err := packageinspect.CandidateOptions("cat/pkg", gentooling.AllowPartial)
					if err != nil {
						t.Fatal(err)
					}
					opts.Files.Root = root
					opts.FollowRepositoryLinks = true
					s.Candidates, err = gentooling.ReadRepositoryCandidates(t.Context(), s.Repositories, opts)
					if err != nil {
						t.Fatal(err)
					}
					rejected := mode == "cache" || mode == "unsupported"
					if rejected != (len(s.Candidates.Candidates) == 0) || rejected != (len(s.Candidates.Issues) > 0) {
						t.Fatalf("inventory %+v", s.Candidates)
					}
					report, err := packageinspect.Build(t.Context(), s, packageinspect.Options{Files: opts.Files, FollowRepositoryLinks: true, Query: "cat/pkg"})
					if mode == "sibling" {
						if err != nil || len(report.Candidates) != 1 || len(report.Diagnostics) != 0 {
							t.Fatalf("sibling cache %v %v", report.Diagnostics, err)
						}
					} else if !packageinspect.IsNotFound(err) || len(report.Candidates) != 0 || len(report.Diagnostics) == 0 {
						t.Fatalf("rejected cache %v %v", report.Diagnostics, err)
					}
				})
			}
		})
	}
}
