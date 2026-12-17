package repositoryquery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func TestPMSVisibleRequiredUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg := &portage.Config{
				MakeConf:      map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "implicit"},
				USE:           []string{"implicit", "undeclared"},
				UseStableMask: []string{"ssl"},
			}
			record := func(version, required string) *metadata.PackageMetadata {
				return &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: version, SLOT: "0", Subslot: "abi", Repository: "repo", EAPI: api, KEYWORDS: "amd64", IUSE: "+ssl", REQUIRED_USE: required}
			}
			db := queryTestDB(t, record("1", "implicit !ssl"), record("2", "ssl"), record("3", "!ssl? ( undeclared )"), record("4", "^^ ( ssl"))
			for _, want := range []string{"1", "2"} {
				if want == "2" {
					cfg.PackageAcceptKeywordRules = []portage.PackageUseRule{{Atom: "cat/pkg:0/abi::repo", Flags: []string{"~amd64"}}}
				}
				got, err := Visible(db, cfg, "cat/pkg")
				if err != nil || len(got) != 1 || got[0].Version != want {
					t.Errorf("want only %s from Visible, got %v %v", want, got, err)
				}
				best, err := BestVisible(db, cfg, "cat/pkg")
				if err != nil || best == nil || best.Version != want {
					t.Errorf("want best %s, got %v %v", want, best, err)
				}
				all, err := AllBestVisible(db, cfg)
				if err != nil || len(all) != 1 || all[0].Version != want {
					t.Errorf("want bulk %s, got %v %v", want, all, err)
				}
			}
			if raw, err := BestMatching(db, "=cat/pkg-4"); err != nil || raw == nil || raw.Version != "4" {
				t.Fatalf("lost diagnostic record: %v %v", raw, err)
			}
		})
	}
}

func TestBinaryRequiredUse(t *testing.T) {
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, USE: []string{"-ssl"}}
	idx := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
		{"CPV": "cat/pkg-1", "KEYWORDS": "amd64", "IUSE": "ssl", "USE": "ssl", "REQUIRED_USE": "ssl"},
		{"CPV": "cat/pkg-2", "KEYWORDS": "amd64", "IUSE": "ssl", "USE": "-ssl", "REQUIRED_USE": "ssl"},
		{"CPV": "cat/pkg-3", "KEYWORDS": "", "IUSE": "ssl", "USE": "ssl", "REQUIRED_USE": "ssl"},
	}}
	if best, err := BestBinary(idx, cfg, "cat/pkg"); err != nil || best["CPV"] != "cat/pkg-1" {
		t.Errorf("binary flags or keywords ignored: %v %v", best, err)
	}
	if raw, err := BestBinaryMetadata(idx, cfg, "=cat/pkg-2"); err != nil || raw == nil {
		t.Errorf("lost diagnostic record %v %v", raw, err)
	}
	cfg.ACCEPT_KEYWORDS = []string{"**"}
	if best, err := BestBinary(idx, cfg, "cat/pkg"); err != nil || best["CPV"] != "cat/pkg-3" {
		t.Errorf("explicit override ignored: %v %v", best, err)
	}
}

// A profile file's EAPI is independent of both its parents and the ebuild.
// The release-only defaults must disappear when another accepted testing
// keyword can admit this version, including on a different architecture.
func TestPMSMixedProfiles(t *testing.T) {
	apis := []string{"7", "8", "9"}
	for _, api := range apis {
		t.Run(api, func(t *testing.T) {
			record := &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", EAPI: api, Repository: "repo", SLOT: "0", Subslot: "abi", KEYWORDS: "amd64 ~arm64", IUSE: "parent leaf locked allowed +hidden"}
			db := queryTestDB(t, record)
			for _, parent := range apis {
				for _, leaf := range apis {
					root := t.TempDir()
					write := func(rel, body string) {
						t.Helper()
						path := filepath.Join(root, rel)
						if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, []byte(body+"\n"), 0644); err != nil {
							t.Fatal(err)
						}
					}
					write("repos.conf", "[repo]\nlocation = "+filepath.Join(root, "repo"))
					write("repo/profiles/base/eapi", parent)
					write("repo/profiles/base/make.defaults", `ARCH="amd64"`)
					write("repo/profiles/base/use.stable", "parent")
					write("repo/profiles/base/package.use.stable.mask", "cat/pkg hidden")
					write("repo/profiles/base/use.stable.mask", "allowed")
					write("repo/profiles/current/parent", "../base")
					write("repo/profiles/current/eapi", leaf)
					write("repo/profiles/current/package.use.stable", "cat/pkg:0/abi leaf")
					write("repo/profiles/current/package.use.stable.force", "cat/pkg:0/abi locked allowed hidden")
					write("repo/profiles/current/package.use.mask", "cat/pkg -allowed")
					if err := os.Symlink(filepath.Join(root, "repo/profiles/current"), filepath.Join(root, "make.profile")); err != nil {
						t.Fatal(err)
					}
					for _, testing := range []bool{false, true} {
						if testing {
							write("package.accept_keywords", "=cat/pkg-1:0/abi::repo ~arm64")
						}
						cfg, err := portage.LoadEffectiveConfigWithEnvironment(root, nil)
						if err != nil {
							t.Fatal(err)
						}
						for flag, want := range map[string]bool{"parent": parent == "9" && !testing, "leaf": leaf == "9" && !testing, "locked": !testing, "allowed": !testing, "hidden": testing} {
							for _, neg := range []bool{false, true} {
								q := "cat/pkg[" + flag + "]"
								if neg {
									q = "cat/pkg[-" + flag + "]"
								}
								got, err := BestVisible(db, cfg, q)
								if err != nil || (got != nil) != (want != neg) {
									t.Fatalf("parent=%s child=%s testing=%t %s got=%t err=%v", parent, leaf, testing, q, got != nil, err)
								}
							}
						}
					}
				}
			}
		})
	}
}

// guru's nerdfonts declares the plain flag before its explicit default.
func TestRepeatedIUSE(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}}
			m := &metadata.PackageMetadata{Category: "media-fonts", Package: "nerdfonts", Version: "3.5.1", EAPI: api, SLOT: "0", KEYWORDS: "amd64", REQUIRED_USE: "|| ( symbols other )"}
			for _, raw := range []string{"symbols other +symbols", "+symbols other symbols", "-symbols other +symbols"} {
				m.IUSE = raw
				cfg.USE = nil
				if !SourceVisible(m, cfg, "amd64") {
					t.Errorf("%q lost explicit default", raw)
				}
				cfg.USE = []string{"-symbols"}
				if SourceVisible(m, cfg, "amd64") {
					t.Errorf("%q overrode user policy", raw)
				}
			}
			cfg.USE = nil
			m.IUSE = "+symbols other -symbols"
			if SourceVisible(m, cfg, "amd64") {
				t.Error("ignored later explicit disable")
			}
		})
	}
}

func TestBulkUsePolicy(t *testing.T) {
	record := func(pkg, version, required string) *metadata.PackageMetadata {
		return &metadata.PackageMetadata{Category: "cat", Package: pkg, Version: version, Repository: "repo", SLOT: "0", Subslot: "abi", EAPI: "9", KEYWORDS: "amd64", IUSE: "ssl +ssl forced other", REQUIRED_USE: required}
	}
	db := queryTestDB(t, record("one", "1", ""), record("one", "2", "forced !ssl implicit"), record("one", "3", "unused? ( other )"), record("two", "1", "ssl !forced implicit"), record("two", "2", "missing"), record("three", "1", "!other"))
	cfg := &portage.Config{
		MakeConf:                  map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "implicit"},
		USE:                       []string{"implicit", "missing"},
		PackageUseRules:           []portage.PackageUseRule{{Atom: "cat/one:0/abi::repo", Flags: []string{"-ssl"}}},
		UseStableForce:            []string{"forced"},
		PackageAcceptKeywordRules: []portage.PackageUseRule{{Atom: "cat/two", Flags: []string{"~amd64"}}},
	}
	for _, policy := range []*portage.Config{cfg, nil} {
		rows, err := AllBestVisible(db, policy)
		if err != nil {
			t.Fatal(err)
		}
		byKey := map[string]string{}
		for _, row := range rows {
			byKey[row.Key()] = row.Version
		}
		for _, cp := range []string{"cat/one", "cat/two", "cat/three"} {
			want, err := BestVisible(db, policy, cp)
			if err != nil {
				t.Fatal(err)
			}
			if want == nil && byKey[cp] != "" || want != nil && byKey[cp] != want.Version {
				t.Fatalf("query %q selected %+v, bulk %v", cp, want, byKey)
			}
		}
		if policy != nil && (byKey["cat/one"] != "2" || byKey["cat/two"] != "1") {
			t.Fatal(byKey)
		}
	}
}

// A mounted root can have a synced tree but no active profile. Repository
// masks must still exclude the same versions from every selection path.
func TestPMSRepositoryMaskSelection(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			write := func(path, body string) {
				t.Helper()
				path = filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("repos.conf", "[repo]\nlocation = "+filepath.Join(root, "repo"))
			write("make.conf", "ARCH=\"amd64\"\nACCEPT_KEYWORDS=\"amd64\"")
			write("repo/profiles/eapi", api)
			write("repo/profiles/package.mask/10", "=cat/pkg-2")
			write("repo/profiles/package.mask/20", "=cat/pkg-3")
			write("repo/profiles/package.mask/.hidden", "=cat/pkg-1")
			write("repo/profiles/package.mask/nested/hidden", "=cat/pkg-1")
			write("repo/profiles/leaf/eapi", api)
			write("repo/profiles/leaf/package.mask", "=cat/pkg-1")
			graph := resolve.NewDepGraph()
			var records []*metadata.PackageMetadata
			index := &binpkg.PackagesIndex{}
			for _, v := range []string{"1", "2", "3"} {
				records = append(records, &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: v, Repository: "repo", SLOT: "0", EAPI: api, KEYWORDS: "amd64"})
				index.Packages = append(index.Packages, binpkg.PackageIndexEntry{"CPV": "cat/pkg-" + v, "SLOT": "0", "repository": "repo", "KEYWORDS": "amd64", "EAPI": api})
				vi := graph.AddVersionFromRepository("cat/pkg", v, "0", "0", false, nil, "amd64", "repo")
				vi.EAPI, vi.DependencyMetadataKnown = api, true
			}
			db := queryTestDB(t, records...)
			for _, stage := range []string{"detached", "user", "active", "profile", "unmasked"} {
				t.Run(stage, func(t *testing.T) {
					want := "1"
					if stage != "detached" {
						write("package.unmask", "=cat/pkg-2")
						want = "2"
					}
					if stage == "active" {
						if err := os.Symlink(filepath.Join(root, "repo/profiles/leaf"), filepath.Join(root, "make.profile")); err != nil {
							t.Fatal(err)
						}
					}
					if stage == "profile" || stage == "unmasked" {
						write("repo/profiles/leaf/package.mask", "=cat/pkg-2")
						write("repo/profiles/package.mask/10", "=cat/pkg-3")
						write("package.unmask", "")
						if stage == "profile" {
							want = "1"
						} else {
							write("package.unmask", "=cat/pkg-2")
						}
					}
					cfg, err := portage.LoadEffectiveConfigWithEnvironment(root, nil)
					if err != nil {
						t.Fatal(err)
					}
					best, err := BestVisible(db, cfg, "cat/pkg")
					if err != nil || best == nil || best.Version != want {
						t.Errorf("best: want %s, got %v (%v)", want, best, err)
					}
					all, err := AllBestVisible(db, cfg)
					if err != nil || len(all) != 1 || all[0].Version != want {
						t.Errorf("bulk: want %s, got %v (%v)", want, all, err)
					}
					binary, err := BestBinary(index, cfg, "cat/pkg")
					if err != nil || binary["CPV"] != "cat/pkg-"+want {
						t.Errorf("binary: want %s, got %v (%v)", want, binary, err)
					}
					options := resolve.DefaultResolveConfig()
					options.PortageConfig = cfg
					plan, err := resolve.Resolve(graph, []string{"cat/pkg"}, options)
					if err != nil || !plan.Verified || len(plan.Install) != 1 || plan.Install[0].Atom.Version.Raw != want {
						t.Errorf("resolve: want %s, got %v (%v)", want, plan, err)
					}
					raw, err := BestMatching(db, "cat/pkg")
					if err != nil || raw == nil || raw.Version != "3" {
						t.Errorf("diagnostic lookup lost the masked version %v %v", raw, err)
					}
				})
			}
		})
	}
}
