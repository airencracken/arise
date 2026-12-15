package walker

import (
	"crypto/md5"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestPMSRepositoryCache(t *testing.T) {
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Portage sandbox is unavailable")
	}
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("master/profiles/repo_name", "master\n")
			write("local/profiles/repo_name", "local\n")
			write("local/metadata/layout.conf", "masters = master\n")
			const outer = "inherit inner\n"
			const inner = "RDEPEND=cat/initial\n"
			write("local/eclass/outer.eclass", outer)
			write("master/eclass/inner.eclass", inner)
			const path = "local/cat/pkg/pkg-1.ebuild"
			source := "# EAPI=0\n\t# comment\n\n EAPI='" + eapi + "'\t# level\nSLOT=0\ninherit outer\nsrc_compile() { die unexpected-phase; }\n"
			write(path, source)
			cache := fmt.Sprintf("EAPI=%s\nSLOT=0\nRDEPEND=cat/initial\nINHERIT=outer\n_eclasses_=outer\t%x\tinner\t%x\n_md5_=%x\n", eapi, md5.Sum([]byte(outer)), md5.Sum([]byte(inner)), md5.Sum([]byte(source)))
			const cachePath = "local/metadata/md5-cache/cat/pkg-1"
			write(cachePath, cache)
			write("local/metadata/md5-cache/cat/deleted-1", cache)
			write("local/metadata/md5-cache/cat/future-1", cache)
			write("local/cat/future/future-1.ebuild", "EAPI=998\ndie must-not-source\n")
			write("local/cat/late/late-1.ebuild", "die must-not-source\nEAPI=8\nSLOT=1\n")
			roots := []string{filepath.Join(root, "master/metadata/md5-cache"), filepath.Join(root, "local/metadata/md5-cache")}
			check := func(want string, cached bool) {
				t.Helper()
				results, errs := WalkEvaluatedEbuildRoots(t.Context(), roots, RepositoryEntries(roots, nil))
				var got []*metadata.PackageMetadata
				for r := range results {
					got = append(got, r)
				}
				for err := range errs {
					t.Error(err)
				}
				if len(got) != 1 {
					t.Fatalf("got %d packages, want only local cat/pkg-1", len(got))
				}
				m := got[0]
				if m.CPV() != "cat/pkg-1" || m.Repository != "local" || m.OverlayIndex != 1 || m.EAPI != eapi || m.RDEPEND != want || !m.Complete() || (m.Unknown["_md5_"] != "") != cached {
					t.Errorf("wanted %s cached=%v, got %+v", want, cached, m)
				}
			}
			check("cat/initial", true)
			write("master/eclass/inner.eclass", "RDEPEND=cat/changed\n")
			check("cat/changed", false)
			write("local/eclass/inner.eclass", "RDEPEND=cat/shadow\n")
			check("cat/shadow", false)
			write("local/eclass/inner.eclass", inner)
			check("cat/initial", true)
			write(path, source+"RDEPEND=cat/source\n")
			check("cat/source cat/initial", false)
			write(path, source)
			write(cachePath, cache+"RDEPEND=cat/duplicate\n")
			check("cat/initial", false)
		})
	}
}

func TestRefreshMaintainerCache(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, "cat/pkg")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const source = "EAPI=8\nSLOT=0\n"
	if err := os.WriteFile(filepath.Join(dir, "pkg-1.ebuild"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	roots := []string{filepath.Join(repo, "metadata/md5-cache")}
	writeCacheEntry(t, roots[0], "cat", "pkg-1", source+fmt.Sprintf("_md5_=%x\n", md5.Sum([]byte(source))))
	for _, email := range []string{"old@example.invalid", "new@example.invalid"} {
		if err := os.WriteFile(filepath.Join(dir, "metadata.xml"), []byte("<pkgmetadata><maintainer><email>"+email+"</email></maintainer></pkgmetadata>"), 0644); err != nil {
			t.Fatal(err)
		}
		results, errs := WalkEvaluatedEbuildRoots(t.Context(), roots, RepositoryEntries(roots, nil))
		record := <-results
		for err := range errs {
			t.Error(err)
		}
		if record == nil || len(record.Maintainers) != 1 || record.Maintainers[0] != email {
			t.Fatalf("wanted %s, got %+v", email, record)
		}
	}
}

func TestPMSRepositoryProfileEAPI(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, text string) {
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			source := "EAPI=" + eapi + "\nSLOT=0\n"
			write("child/metadata/layout.conf", "masters = base\n")
			write("child/profiles/repo_name", "child\n")
			write("base/profiles/repo_name", "base\n")
			write("child/cat/pkg/pkg-1.ebuild", source)
			write("child/metadata/md5-cache/cat/pkg-1", fmt.Sprintf("EAPI=%s\nSLOT=0\n_md5_=%x\n", eapi, md5.Sum([]byte(source))))
			roots := []string{filepath.Join(dir, "base/metadata/md5-cache"), filepath.Join(dir, "child/metadata/md5-cache")}
			repos := RepositoryEntries(roots, nil)
			for _, tc := range []struct {
				child, base string
				valid       bool
			}{
				{eapi, "0", true}, {"98", eapi, false}, {eapi, "future", false}, {"8\n9", "0", false}, {eapi, "9", true},
			} {
				write("child/profiles/eapi", tc.child+"\n")
				write("base/profiles/eapi", tc.base+"\n")
				results, errs := WalkEvaluatedEbuildRoots(t.Context(), roots[1:], repos)
				count := 0
				for range results {
					count++
				}
				var failure error
				for err := range errs {
					failure = err
				}
				if tc.valid && (failure != nil || count != 1) || !tc.valid && (failure == nil || !strings.Contains(failure.Error(), "EAPI") || count != 0) {
					t.Errorf("child=%q master=%q indexed=%d err=%v", tc.child, tc.base, count, failure)
				}
			}
		})
	}
}
