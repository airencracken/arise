package integration

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/walker"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSRecipeTree(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range pmscheck.TreeCases(api) {
				t.Run(tc.Name, func(t *testing.T) {
					dir, err := pmscheck.MakeTree(api, tc.Args)
					if err != nil {
						t.Fatal(err)
					}
					defer os.RemoveAll(dir)
					repo := filepath.Join(dir, "repo")
					master := filepath.Join(dir, "master")
					repos := []portage.RepoEntry{{Name: "repo", Location: repo}}
					if _, err := os.Stat(master); err == nil {
						repos[0].Masters = []string{"master"}
						repos = append(repos, portage.RepoEntry{Name: "master", Location: master})
					} else if !os.IsNotExist(err) {
						t.Fatal(err)
					}
					if tc.Name == "unknown" {
						if err := syscall.Mkfifo(filepath.Join(repo, "profiles/future"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					check := func(reader string, got []string, err error) {
						t.Helper()
						if tc.Want == "unsupported" {
							if err == nil || !strings.Contains(err.Error(), "unsupported") || len(got) > 0 {
								t.Errorf("%s returned %v, %v", reader, got, err)
							}
							return
						}
						slices.Sort(got)
						want := strings.Fields(tc.Want)[1:]
						if err != nil || !slices.Equal(got, want) {
							t.Errorf("%s got %q want %q (%v)", reader, got, want, err)
						}
					}
					out, errs := walker.WalkEvaluatedEbuildRoots(t.Context(), []string{filepath.Join(repo, "metadata/md5-cache")}, repos)
					var cpvs []string
					for m := range out {
						cpvs = append(cpvs, m.CPV())
					}
					var failures []error
					for err := range errs {
						failures = append(failures, err)
					}
					check("index", cpvs, errors.Join(failures...))
					lookup := func(name string, r *walker.PackageReader, err error) {
						t.Helper()
						var ids []string
						if err == nil {
							versions, e := r.Versions("cat/pkg")
							err = e
							for _, v := range versions {
								if v.EAPI != api || v.Repository != "repo" {
									t.Errorf("%s returned %+v", name, v)
								}
								ids = append(ids, "cat/pkg-"+v.Version)
							}
							if got, e := r.Versions("cat/CVS"); e != nil || len(got) != 0 {
								t.Errorf("%s CVS %v %v", name, got, e)
							}
						}
						check(name, ids, err)
					}
					reader, err := walker.NewPackageReader(repo, repos)
					lookup("search", reader, err)
					reader, err = walker.NewSourceReader(repo, repos)
					lookup("repair", reader, err)
					if len(repos) == 1 {
						reader, err = walker.NewHeaderReader(repo)
						lookup("header", reader, err)
					}
				})
			}
		})
	}
}
