package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/packageinspect"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/walker"
	"github.com/airencracken/gentooling"
)

// One repository, observed through the indexer, search expansion, package
// inspection and actual worker preflight. Change the tree between queries.
func TestPMSTreeReaders(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			repo := filepath.Join(root, "repo")
			master := filepath.Join(root, "master")
			write := func(name, data string) {
				t.Helper()
				p := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			link := func(name, target string) {
				t.Helper()
				p := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
			}
			move := func(from, to string) {
				t.Helper()
				if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
					t.Fatal(err)
				}
			}
			write("master/profiles/repo_name", "master\n")
			write("repo/profiles/repo_name", "repo\n")
			write("repo/metadata/layout.conf", "masters = master\n")
			write("repo/profiles/eapi", api+"\n")
			write("repo/profiles/categories", "cat\nabsent\n")
			write("master/profiles/categories", "base\n")
			source := "EAPI=" + api + "\nSLOT=0\nDESCRIPTION=initial\npkg_pretend() { [[ $PF == probe-1 ]] || die wrong-name; }\n"
			const recipe = "repo/cat/probe/probe-1.ebuild"
			const cache = "repo/metadata/md5-cache/cat/probe-1"
			write(recipe, source)
			write("repo/cat/probe/wrong-2.ebuild", "EAPI="+api+"\ndie misnamed\n")
			write("repo/metadata/md5-cache/cat/probe-2", "EAPI="+api+"\nSLOT=99\n")
			repos := []portage.RepoEntry{{Name: "repo", Location: repo, Masters: []string{"master"}}, {Name: "master", Location: master}}
			roots := []string{filepath.Join(repo, "metadata/md5-cache")}
			cfg := &rebuild.RebuildConfig{Repository: "repo", RepoDir: repo, Repositories: repos, RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), PhaseProtocol: true, WorkDirBase: filepath.Join(root, "tmp"), PhaseLogDir: filepath.Join(root, "log"), JournalDir: filepath.Join(root, "journal")}
			if err := os.MkdirAll(cfg.VdbDir, 0755); err != nil {
				t.Fatal(err)
			}
			db, err := ingest.OpenDB(filepath.Join(root, "index"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			check := func(name string, visible, cached bool, description string) {
				t.Helper()
				t.Run(name, func(t *testing.T) {
					t.Helper()
					unsupported := name == "unsupported"
					out, errs := walker.WalkEvaluatedEbuildRoots(t.Context(), roots, repos)
					var records []*metadata.PackageMetadata
					for m := range out {
						records = append(records, m)
					}
					var failures []error
					for e := range errs {
						failures = append(failures, e)
					}
					want := 0
					if visible {
						want = 1
					}
					if len(records) != want || (len(failures) > 0) != unsupported {
						t.Errorf("index returned %d records and %v", len(records), failures)
					} else if visible {
						m := records[0]
						if m.CPV() != "cat/probe-1" || m.DESCRIPTION != description || (m.Unknown["_md5_"] != "") != cached {
							t.Errorf("index got %s %q cached=%t", m.CPV(), m.DESCRIPTION, m.Unknown["_md5_"] != "")
						}
					}
					// Keep one persistent index across all repository changes.
					if !unsupported {
						updates := make(chan *metadata.PackageMetadata, len(records))
						for _, m := range records {
							updates <- m
						}
						close(updates)
						_, seen, err := ingest.ReconcileWithProgress(db, updates, nil)
						if err != nil {
							t.Fatal(err)
						}
						if _, err := ingest.RemoveMissing(db, seen); err != nil {
							t.Fatal(err)
						}
						got, err := ingest.QueryVersions(db, "cat/probe")
						if err != nil || len(got) != want || visible && got[0].DESCRIPTION != description {
							t.Errorf("incremental index returned %+v: %v", got, err)
						}
					}
					reader, err := walker.NewPackageReader(repo, repos)
					if (err != nil) != unsupported {
						t.Errorf("direct reader: %v", err)
					}
					if err == nil {
						for _, cp := range []string{"absent/probe", "cat/CVS", "metadata/probe"} {
							if found, err := reader.Versions(cp); err != nil || len(found) != 0 {
								t.Errorf("unexpected versions for %s: %+v, %v", cp, found, err)
							}
						}
						versions, err := reader.Versions("cat/probe")
						if err != nil || len(versions) != want || visible && (versions[0].Version != "1" || (versions[0].Metadata != nil) != cached) {
							t.Errorf("search returned %+v, %v", versions, err)
						}
					}
					err = rebuild.PreflightPackageContext(t.Context(), "cat/probe-1", cfg)
					if (err == nil) != visible {
						t.Errorf("preflight visible=%t, error %v", visible, err)
					}
					snapshot := gentooling.SystemSnapshot{Config: gentooling.EffectiveConfig{Variables: map[string]string{"ARCH": "amd64"}}, Repositories: []gentooling.Repository{{Name: "repo", Location: repo, Masters: []string{"master"}}, {Name: "master", Location: master}}}
					options, err := packageinspect.CandidateOptions("cat/probe", gentooling.AllowPartial)
					if err != nil {
						t.Fatal(err)
					}
					options.FollowRepositoryLinks = true
					snapshot.Candidates, err = gentooling.ReadRepositoryCandidates(t.Context(), snapshot.Repositories[:1], options)
					if err != nil {
						t.Fatal(err)
					}
					report, err := packageinspect.Build(t.Context(), snapshot, packageinspect.Options{FollowRepositoryLinks: true, Query: "cat/probe"})
					if err != nil && !packageinspect.IsNotFound(err) {
						t.Fatal(err)
					}
					if !cached {
						want = 0
					}
					if len(report.Candidates) != want {
						t.Errorf("inspect returned %d candidates, %v %v", len(report.Candidates), report.Diagnostics, err)
					}
				})
			}
			write("repo/cat/CVS/CVS-1.ebuild", source)
			write("repo/cat/.hidden/hidden-1.ebuild", source)
			write("repo/profiles/unknown", "EAPI=99\n")
			write("repo/metadata/probe/probe-1.ebuild", source)
			write("repo/ChangeLog", "not a package\n")
			check("fresh", true, false, "initial")
			move("repo/profiles/categories", "categories")
			move("master/profiles/categories", "master-categories")
			check("implicit", true, false, "initial")
			move("master-categories", "master/profiles/categories")
			move("categories", "repo/profiles/categories")
			write(cache, "EAPI="+api+"\nSLOT=0\nDESCRIPTION=initial\n_md5_="+metadata.SourceDigest([]byte(source))+"\n")
			check("cached", true, true, "initial")
			write("repo/profiles/categories", "# deliberately empty\n")
			check("empty", false, false, "")
			write("repo/profiles/categories", "cat\n")
			move(recipe, "repo/cat/probe/other-1.ebuild")
			check("misnamed", false, false, "")
			move("repo/cat/probe/other-1.ebuild", recipe)
			link("repo/cat/probe/probe-3.ebuild", ".")
			check("directory", true, true, "initial")
			move(recipe, "stored")
			link(recipe, "../../../stored")
			check("source-link", true, true, "initial")
			move(cache, "record")
			link(cache, "../../../../record")
			check("cache-link", true, true, "initial")
			write("repo/profiles/categories", "local\n")
			check("excluded", false, false, "")
			write("master/profiles/categories", "cat\n")
			check("inherited", true, true, "initial")
			write("master/profiles/eapi", "99\n")
			check("unsupported", false, false, "")
			write("master/profiles/eapi", "7\n")
			write("stored", source+"DESCRIPTION=updated\n")
			check("stale", true, false, "updated")
			move("stored", "removed")
			check("dangling", false, false, "")
			move("repo/cat/probe", "other")
			check("missing", false, false, "")
			write("repo/cat/probe", "not a directory")
			check("file", false, false, "")
			move("repo/cat/probe", "placeholder")
			move("removed", "stored")
			link("repo/cat/probe", "../../other")
			// The link target is now resolved relative to the real package directory.
			move("other/probe-1.ebuild", "old-link")
			link("other/probe-1.ebuild", "../stored")
			check("restored", true, false, "updated")
			// The kernel must resolve the link *before* the parent component.
			write("real/child/data", "")
			move("stored", "real/stored")
			link("other/child", "../real/child")
			move("other/probe-1.ebuild", "previous")
			link("other/probe-1.ebuild", "child/../stored")
			check("parent-link", true, false, "updated")
		})
	}
}
