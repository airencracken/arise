package walker

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func treeFile(t *testing.T, root, relative, data string) {
	t.Helper()
	writeCacheEntry(t, root, filepath.Dir(relative), filepath.Base(relative), data)
}

func treeLink(t *testing.T, root, relative, target string) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func indexedTree(t *testing.T, roots []string) ([]*metadata.PackageMetadata, []error) {
	t.Helper()
	out, failures := WalkEvaluatedEbuildRoots(t.Context(), roots, RepositoryEntries(roots, nil))
	return drainChannels(t, out, failures)
}

func checkTreePackages(t *testing.T, roots []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	for _, evaluated := range []bool{false, true} {
		var records []*metadata.PackageMetadata
		var errs []error
		if evaluated {
			records, errs = indexedTree(t, roots)
		} else {
			out, failures := WalkUncachedEbuildRootsWithPortageCache(roots, "")
			records, errs = drainChannels(t, out, failures)
		}
		var got []string
		for _, m := range records {
			got = append(got, m.CPV())
		}
		slices.Sort(got)
		if len(errs) != 0 || !slices.Equal(got, want) {
			t.Errorf("evaluated=%t: got %v, errors %v, want %v", evaluated, got, errs, want)
		}
	}
}

// PMS 4.1–3. Follow the directory entries as the OS would, but keep the
// logical package identity and never recurse into package support files.
func TestPMSRepositoryLayout(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			base := t.TempDir()
			treeFile(t, base, "tree/profiles/repo_name", "linked\n")
			treeFile(t, base, "tree/profiles/categories", "cat\n")
			treeFile(t, base, "shared/recipe", "EAPI="+eapi+"\nSLOT=0\nDESCRIPTION=\"$PF\"\n")
			treeLink(t, base, "repo", "tree")
			treeLink(t, base, "tree/cat", "../category")
			treeLink(t, base, "category/pkg", "../package")
			treeLink(t, base, "package/pkg-1-r01.ebuild", "../shared/recipe")
			treeLink(t, base, "package/pkg-2.ebuild", "missing")
			treeLink(t, base, "package/pkg-3.ebuild", ".")
			treeLink(t, base, "package/files", "..")
			roots := []string{filepath.Join(base, "repo/metadata/md5-cache")}
			checkTreePackages(t, roots, "cat/pkg-1-r01")
			source := "EAPI=" + eapi + "\nSLOT=0\ninherit linked\n"
			class := "DESCRIPTION=\"$PF\"\n"
			treeFile(t, base, "shared/recipe", source)
			treeFile(t, base, "shared/linked", class)
			treeLink(t, base, "tree/eclass/linked.eclass", "../../shared/linked")
			treeFile(t, base, "shared/record", fmt.Sprintf("EAPI=%s\nSLOT=0\nDESCRIPTION=pkg-1-r01\n_eclasses_=linked\t%s\n_md5_=%s\n", eapi, metadata.SourceDigest([]byte(class)), metadata.SourceDigest([]byte(source))))
			treeLink(t, base, "tree/metadata/md5-cache/cat/pkg-1-r01", "../../../../shared/record")
			for _, cached := range []bool{true, false} {
				want := "pkg-1-r01"
				if !cached {
					want = "changed"
					treeFile(t, base, "shared/linked", "DESCRIPTION=changed\n")
				}
				records, errs := indexedTree(t, roots)
				if len(errs) != 0 || len(records) != 1 {
					t.Fatalf("records %v errors %v", records, errs)
				}
				m := records[0]
				if m.DESCRIPTION != want || (m.Unknown["_md5_"] != "") != cached {
					t.Fatalf("cached=%t, got %+v", cached, m)
				}
			}
		})
	}
}

func TestPMSRepositoryNonPackages(t *testing.T) {
	repo := t.TempDir()
	treeFile(t, repo, "profiles/repo_name", "fixture\n")
	for _, name := range []string{"cat/CVS/CVS-1", "cat/pkg/pkg-1.2junk", "cat/pkg/pkg-2-3", "cat/pkg/wrong-2", "cat/pkg/pkg-bogus", "cat/pkg/pkg-", "cat/pkg/files/pkg-3", "cat/.work/.work-1", "cat/pkg-1/pkg-1-2", "cat/pkg/pkg-3.", "cat/empty/empty-0.*"} {
		treeFile(t, repo, name+".ebuild", "EAPI=8\ndie unexpected-source\n")
	}
	for _, valid := range []string{"cat/pkg/pkg-2a_rc1", "cat/files/files-1", "cat/next-/next--1"} {
		treeFile(t, repo, valid+".ebuild", "EAPI=8\nSLOT=0\n")
	}
	checkTreePackages(t, []string{filepath.Join(repo, "metadata/md5-cache")}, "cat/pkg-2a_rc1", "cat/files-1", "cat/next--1")
}

func TestPMSRepositoryCategories(t *testing.T) {
	base := t.TempDir()
	treeFile(t, base, "parent/profiles/categories", "# provided by master\ncat\n\nabsent\n")
	treeFile(t, base, "parent/profiles/repo_name", "parent\n")
	treeFile(t, base, "child/profiles/categories", "local\n")
	treeFile(t, base, "child/profiles/repo_name", "child\n")
	treeFile(t, base, "child/metadata/layout.conf", "masters = parent\n")
	for _, cat := range []string{"cat", "local", "support"} {
		treeFile(t, base, "child/"+cat+"/pkg/pkg-1.ebuild", "EAPI=8\nSLOT=0\n")
	}
	checkTreePackages(t, []string{filepath.Join(base, "parent/metadata/md5-cache"), filepath.Join(base, "child/metadata/md5-cache")}, "cat/pkg-1", "local/pkg-1")
}

func TestPMSRepositoryLinkFailure(t *testing.T) {
	root := t.TempDir()
	treeFile(t, root, "profiles/repo_name", "fixture\n")
	treeLink(t, root, "cat/pkg/pkg-1.ebuild", "pkg-1.ebuild")
	records, errs := indexedTree(t, []string{filepath.Join(root, "metadata/md5-cache")})
	if len(errs) == 0 || len(records) != 0 {
		t.Fatalf("loop produced %v, errors %v", records, errs)
	}
}
