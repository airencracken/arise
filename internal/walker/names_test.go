package walker

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

func TestPMSRepositoryIdentity(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, mode := range []string{"categories", "cached", "evaluated", "alias", "invalid"} {
				t.Run(mode, func(t *testing.T) {
					base := t.TempDir()
					var roots []string
					var entries []portage.RepoEntry
					for _, name := range []string{"left", "right"} {
						dir := filepath.Join(base, name)
						roots = append(roots, filepath.Join(dir, "metadata/md5-cache"))
						treeFile(t, dir, "profiles/repo_name", "_shared-\n")
						treeFile(t, dir, "profiles/eapi", api+"\n")
						cat := "cat"
						if mode == "categories" {
							cat = name
						}
						treeFile(t, dir, "profiles/categories", cat+"\n")
						src := "EAPI=" + api + "\nSLOT=0\ninherit identity\n"
						class := "DESCRIPTION=" + name + "\n"
						treeFile(t, dir, "eclass/identity.eclass", class)
						treeFile(t, dir, cat+"/pkg/pkg-1.ebuild", src)
						if mode == "cached" {
							treeFile(t, dir, "metadata/md5-cache/cat/pkg-1", fmt.Sprintf("EAPI=%s\nSLOT=0\nDESCRIPTION=%s\n_eclasses_=identity\t%s\n_md5_=%s\n", api, name, metadata.SourceDigest([]byte(class)), metadata.SourceDigest([]byte(src))))
						}
						if mode == "alias" {
							entries = append(entries, portage.RepoEntry{Name: name, Location: dir})
						}
						if mode == "invalid" && name == "left" {
							treeFile(t, dir, "profiles/eapi", "99\n")
						}
					}
					for _, reverse := range []bool{false, true} {
						if reverse {
							roots[0], roots[1] = roots[1], roots[0]
						}
						if mode == "categories" {
							checkTreePackages(t, roots, "left/pkg-1", "right/pkg-1")
							continue
						}
						out, failures := WalkEvaluatedEbuildRoots(t.Context(), roots, RepositoryEntries(roots, entries))
						records, errs := drainChannels(t, out, failures)
						if mode == "invalid" {
							if len(errs) != 1 || !strings.Contains(errs[0].Error(), "99") || len(records) != 1 || records[0].DESCRIPTION != "right" {
								t.Fatalf("unsupported profile leaked across roots: %v %v", records, errs)
							}
							continue
						}
						if len(errs) > 0 || len(records) != 2 {
							t.Fatalf("records=%d errors=%v", len(records), errs)
						}
						seen := map[string]bool{}
						for _, m := range records {
							root := filepath.Base(m.RepositoryPath)
							if m.Repository != "_shared-" || m.DESCRIPTION != root || seen[root] || mode == "cached" && m.Unknown["_md5_"] == "" {
								t.Errorf("%s: %s::%s description=%q cached=%t", root, m.CPV(), m.Repository, m.DESCRIPTION, m.Unknown["_md5_"] != "")
							}
							seen[root] = true
						}
					}
				})
			}
		})
	}
}

func TestPMSTreeNames(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct{ name, path, good, bad string }{
				{"category", "profiles/categories", "_a+.-", ".bad"},
				{"repository", "profiles/repo_name", "_valid-", "repo-1_alpha2-r0"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					dir := t.TempDir()
					treeFile(t, dir, "profiles/eapi", api+"\n")
					treeFile(t, dir, "profiles/categories", "_a+.-\n")
					treeFile(t, dir, "profiles/repo_name", "_valid-\n")
					treeFile(t, dir, "_a+.-/pkg/pkg-1.ebuild", "EAPI="+api+"\nSLOT=0\n")
					roots := []string{filepath.Join(dir, "metadata/md5-cache")}
					treeFile(t, dir, tc.path, tc.good+"\n")
					checkTreePackages(t, roots, "_a+.-/pkg-1")
					treeFile(t, dir, tc.path, tc.bad+"\n")
					if records, errs := indexedTree(t, roots); len(records) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), tc.path) {
						t.Fatalf("accepted or misdiagnosed %s: %v %v", tc.bad, records, errs)
					}
				})
			}
			t.Run("package", func(t *testing.T) {
				dir := t.TempDir()
				treeFile(t, dir, "profiles/repo_name", "tree\n")
				treeFile(t, dir, "profiles/categories", "cat\n")
				for _, pn := range []string{"_lib++-", "_x-1foo", "9patch", "foo-1-r2-extra", "name-r0"} {
					treeFile(t, dir, "cat/"+pn+"/"+pn+"-1.ebuild", "EAPI="+api+"\nSLOT=0\n")
				}
				for _, pn := range []string{"+bad", "-bad", ".bad", "bad.name", "bad-2", "bad-1a_p4-r0", "bad-0_rc", "CVS"} {
					treeFile(t, dir, "cat/"+pn+"/"+pn+"-1.ebuild", "EAPI="+api+"\ndie invalid-package\n")
				}
				checkTreePackages(t, []string{filepath.Join(dir, "metadata/md5-cache")}, "cat/_lib++--1", "cat/_x-1foo-1", "cat/9patch-1", "cat/foo-1-r2-extra-1", "cat/name-r0-1")
			})
			t.Run("support", func(t *testing.T) {
				dir := t.TempDir()
				treeFile(t, dir, "profiles/repo_name", "tree\n")
				treeFile(t, dir, "profiles/categories", "cat\nempty\n")
				treeFile(t, dir, "cat/pkg/pkg-1.ebuild", "EAPI="+api+"\nSLOT=0\n")
				for _, category := range []string{"skeleton", "distfiles", "licenses", "metadata", "profiles", "eclass", ".snapshot", "scripts"} {
					treeFile(t, dir, category+"/demo/demo-1.ebuild", "EAPI="+api+"\ndie support-file\n")
				}
				checkTreePackages(t, []string{filepath.Join(dir, "metadata/md5-cache")}, "cat/pkg-1")
			})
		})
	}
}

func TestPMSMasterIdentity(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			var roots []string
			for _, dir := range []string{"one", "two", "child"} {
				name := "master"
				if dir == "child" {
					name = dir
				}
				treeFile(t, base, dir+"/profiles/repo_name", name+"\n")
				treeFile(t, base, dir+"/profiles/eapi", api+"\n")
				if dir != "child" {
					treeFile(t, base, dir+"/eclass/origin.eclass", "DESCRIPTION="+dir+"\n")
				}
				roots = append(roots, filepath.Join(base, dir, "metadata/md5-cache"))
			}
			treeFile(t, base, "child/metadata/layout.conf", "masters = master\n")
			treeFile(t, base, "child/cat/pkg/pkg-1.ebuild", "EAPI="+api+"\nSLOT=0\ninherit origin\n")
			treeLink(t, base, "alias", "one")
			for _, tc := range []struct {
				name    string
				entries []portage.RepoEntry
				want    string
			}{
				{"ambiguous", RepositoryEntries(roots, nil), ""},
				{"symlink", RepositoryEntries(append(roots[:1:1], filepath.Join(base, "alias/metadata/md5-cache"), roots[2]), nil), "one"},
				{"alias", RepositoryEntries([]string{roots[1], roots[2]}, []portage.RepoEntry{{Name: "configured", Location: filepath.Join(base, "two")}}), "two"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					out, failures := WalkEvaluatedEbuildRoots(t.Context(), roots[2:], tc.entries)
					records, errs := drainChannels(t, out, failures)
					if tc.want == "" {
						if len(records) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "ambiguous") || !strings.Contains(errs[0].Error(), "master") ||
							!strings.Contains(errs[0].Error(), filepath.Join(base, "one")) || !strings.Contains(errs[0].Error(), filepath.Join(base, "two")) {
							t.Fatalf("ambiguous master: %v %v", records, errs)
						}
					} else if len(records) != 1 || len(errs) != 0 || records[0].DESCRIPTION != tc.want {
						t.Fatalf("want %s: %v %v", tc.want, records, errs)
					}
				})
			}
		})
	}
}

func TestPMSCacheDeclarations(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			treeFile(t, dir, "profiles/repo_name", "tree\n")
			treeFile(t, dir, "profiles/categories", "cat\n")
			src := "EAPI=" + api + "\nSLOT='_a/2'\nIUSE='+feature a@b off'\nKEYWORDS='-* ~amd64'\nLICENSE='|| ( MIT GPL-2+ off? ( _A.B ) )'\nDESCRIPTION=source\n"
			treeFile(t, dir, "cat/pkg/pkg-1.ebuild", src)
			cache := strings.ReplaceAll(src, "'", "")
			cache = strings.Replace(cache, "DESCRIPTION=source", "DESCRIPTION=cache", 1) + "_md5_=" + metadata.SourceDigest([]byte(src)) + "\n"
			for _, tc := range []struct{ name, good, bad string }{
				{"slot", "_a/2", ".bad/2"},
				{"use", "a@b", "_bad"},
				{"keyword", "~amd64", "~-amd64"},
				{"license", "_A.B", "+invalid"},
				{"valid", "", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					treeFile(t, dir, "metadata/md5-cache/cat/pkg-1", strings.Replace(cache, tc.good, tc.bad, 1))
					records, errs := indexedTree(t, []string{filepath.Join(dir, "metadata/md5-cache")})
					if len(records) != 1 || len(errs) > 0 {
						t.Fatalf("records=%v errors=%v", records, errs)
					}
					got := records[0]
					want := "source"
					if tc.name == "valid" {
						want = "cache"
					}
					if got.DESCRIPTION != want || (got.Unknown["_md5_"] != "") != (want == "cache") {
						t.Errorf("description=%q, expected %s", got.DESCRIPTION, want)
					}
				})
			}
		})
	}
}

func TestPMSHeaderIdentity(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name        string
				unsupported []string
			}{
				{"defined", []string{"0", "1", "2", "3", "4", "5", "6"}},
				{"reserved", []string{"0" + api, strings.Repeat("9", 80), "paludis-" + api}},
				{"names", []string{"", "." + api, "-" + api, "+" + api, api + "+custom", "_vendor-1.0"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					dir := t.TempDir()
					treeFile(t, dir, "profiles/repo_name", "tree\n")
					treeFile(t, dir, "profiles/categories", "cat\n")
					treeFile(t, dir, "cat/pkg/pkg-1.ebuild", "EAPI="+api+"\nSLOT=0\n")
					for i, level := range tc.unsupported {
						pf := fmt.Sprintf("pkg-%d", i+2)
						src := "EAPI='" + level + "'\ndie unsupported\n"
						treeFile(t, dir, "cat/pkg/"+pf+".ebuild", src)
						treeFile(t, dir, "metadata/md5-cache/cat/"+pf, "EAPI="+api+"\nSLOT=0\n_md5_="+metadata.SourceDigest([]byte(src))+"\n")
					}
					checkTreePackages(t, []string{filepath.Join(dir, "metadata/md5-cache")}, "cat/pkg-1")
				})
			}
		})
	}
}
