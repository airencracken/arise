package repoaudit

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestRunReportsRepositoryCompatibilitySurfaces(t *testing.T) {
	repository := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repository, "eclass"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(repository, "eclass", "base.eclass"), "inherit missing\nprobe() { has_version \"dev-lang/rust:${slot}\"; }\n")
	write(filepath.Join(repository, "cat", "pkg", "pkg-1.ebuild"), "EAPI=8\nif true; then\n inherit base\nfi\nsrc_install() { dobin pkg; }\n")
	worker := filepath.Join(repository, "worker.sh")
	write(worker, "has_version() { :; }\ndobin() { :; }\n")

	report, err := Run(repository, worker)
	if err != nil {
		t.Fatal(err)
	}
	if report.Ebuilds != 1 || report.Eclasses != 1 || report.EAPIs["8"] != 1 {
		t.Fatalf("unexpected counts: %#v", report)
	}
	if len(report.MissingInherits) != 1 || report.MissingInherits[0].Eclass != "missing" {
		t.Fatalf("missing inherits: %#v", report.MissingInherits)
	}
	if report.QueryClasses["variable"] != 1 {
		t.Fatalf("query classes: %#v", report.QueryClasses)
	}
	if len(report.InheritDifferences) == 0 {
		t.Fatal("expected parser/static inheritance difference")
	}
}

func TestFindCycles(t *testing.T) {
	cycles := findCycles(map[string][]string{"a": {"b"}, "b": {"a"}})
	if len(cycles) != 1 || len(cycles[0]) != 3 {
		t.Fatalf("cycles = %#v", cycles)
	}
}

func TestInheritCacheEvidence(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, "metadata/md5-cache/cat")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := sourceFile{relative: "cat/pkg/pkg-1.ebuild", data: "EAPI=9\n", static: []string{"base", "live"}}
	hash := fmt.Sprintf("_md5_=%x\n", md5.Sum([]byte(file.data)))
	dirClasses := filepath.Join(repo, "eclass")
	if err := os.MkdirAll(dirClasses, 0755); err != nil {
		t.Fatal(err)
	}
	digests := metadata.NewEclassDigests(dirClasses)
	for _, name := range []string{"base", "live", "third"} {
		if err := os.WriteFile(filepath.Join(dirClasses, name+".eclass"), []byte(name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	closure := fmt.Sprintf("_eclasses_=base\t%x\tlive\t%x\tthird\t%x\n", md5.Sum([]byte("base")), md5.Sum([]byte("live")), md5.Sum([]byte("third")))
	for _, tc := range []struct{ body, want string }{
		{hash + closure + "INHERIT=base\n", "parser"},
		{hash + closure + "INHERIT=live base\n", "static"},
		{hash + closure + "INHERIT=third\n", "neither"},
		{"_md5_=different\nINHERIT=base\n", "stale"},
		{hash + closure + "INHERITED=base\n", "unavailable"},
		{hash + "INHERIT=base\nINHERIT=live\n", "unavailable"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "pkg-1"), []byte(tc.body), 0644); err != nil {
			t.Fatal(err)
		}
		if got := readSourceCache(repo, file, digests).match(file.static, []string{"base"}); got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}

func TestAuditDependencyCache(t *testing.T) {
	repo := t.TempDir()
	for _, dir := range []string{"metadata/md5-cache/cat", "cat/pkg", "eclass"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	const source = "EAPI=8\nSLOT=0\n"
	hash := fmt.Sprintf("_md5_=%x\n", md5.Sum([]byte(source)))
	for i, cache := range []string{
		hash + "EAPI=8\nBDEPEND=app-arch/rpm[lzma(+),lzma(+)]\n",
		hash + "EAPI=8\nPDEPEND=dev/lib:=\n",
		hash + "EAPI=8\nRDEPEND=|| (\n",
		"_md5_=stale\nEAPI=8\nPDEPEND=dev/lib:=\n",
		hash + "EAPI=7\nDEPEND=dev/lib\n",
		hash + "EAPI=8\n_eclasses_=missing\t0123456789abcdef0123456789abcdef\nDEPEND=dev/missing\n",
		hash + "EAPI=8\nRDEPEND=dev/lib\nRDEPEND=dev/other\n",
	} {
		name := fmt.Sprintf("pkg-%d", i)
		if err := os.WriteFile(filepath.Join(repo, "cat/pkg", name+".ebuild"), []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "metadata/md5-cache/cat", name), []byte(cache), 0644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Run(repo, "../phaseproto/worker.sh")
	if err != nil {
		t.Fatal(err)
	}
	if r.DependencyRecords != 3 || r.DependencySkipped != 4 || r.DependencyFields != 3 || len(r.DependencyFailures) != 2 || r.DependencyFailures[0].Field != "PDEPEND" || r.DependencyFailures[1].Path != "cat/pkg/pkg-2.ebuild" {
		t.Fatalf("cache coverage: %d %d %d %+v", r.DependencyRecords, r.DependencySkipped, r.DependencyFields, r.DependencyFailures)
	}
}

func TestInheritAfterLongDeclaration(t *testing.T) {
	source := "inherit first\nIUSE=" + strings.Repeat("x", 65537) + "\ninherit last first # comment"
	if got := staticInherits(source); !slices.Equal(got, []string{"first", "last"}) {
		t.Fatalf("inherit after long IUSE was lost: %v", got)
	}
}
