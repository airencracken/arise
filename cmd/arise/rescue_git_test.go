package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/metadata"
)

const gitBase = "EAPI=8\nDESCRIPTION=\"history fixture\"\nHOMEPAGE=\"https://example.org\"\nSLOT=\"0\"\nKEYWORDS=\"amd64\"\nLICENSE=\"MIT\"\n"

type gitFixture struct {
	t                *testing.T
	root, repo, dist string
}

func gitTestFixture(t *testing.T) gitFixture {
	t.Helper()
	root := t.TempDir()
	f := gitFixture{t, root, filepath.Join(root, "repo"), filepath.Join(root, "dist")}
	config := filepath.Join(root, "etc/portage")
	db := filepath.Join(root, "var/db/pkg")
	t.Cleanup(setMoveInstGlobals(t, root, db, f.repo, config))
	original := *distfilesDir
	*distfilesDir = f.dist
	t.Cleanup(func() { *distfilesDir = original })
	t.Setenv("EPREFIX", "")
	t.Setenv("PORTAGE_CONFIGROOT", root)
	for key, value := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "CONTENTS": "dir /opt", "BUILD_TIME": "1"} {
		healthWrite(t, filepath.Join(db, "cat/tool-1", key), value+"\n")
	}
	healthWrite(t, filepath.Join(config, "repos.conf"), "[gentoo]\nlocation = "+f.repo+"\n")
	healthWrite(t, filepath.Join(config, "make.conf"), "ACCEPT_KEYWORDS=\"amd64\"\nACCEPT_LICENSE=\"*\"\n")
	for path, value := range map[string]string{"profiles/repo_name": "gentoo\n", "profiles/eapi": "8\n", "profiles/local/eapi": "8\n", "profiles/local/make.defaults": "ARCH=\"amd64\"\nCHOST=\"x86_64-pc-linux-gnu\"\n", "profiles/categories": "cat\n", "profiles/arch.list": "amd64\n", "metadata/layout.conf": "masters =\nthin-manifests = true\n", "licenses/MIT": "test\n", "eclass/local.eclass": "# pinned\n"} {
		healthWrite(t, filepath.Join(f.repo, path), value)
	}
	if err := os.Symlink(filepath.Join(f.repo, "profiles/local"), filepath.Join(config, "make.profile")); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q", "-b", "master")
	return f
}

func (f gitFixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.repo
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + f.root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.org", "GIT_OPTIONAL_LOCKS=0"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f gitFixture) commit(v int, extra string) string {
	f.t.Helper()
	dir := filepath.Join(f.repo, "cat/tool")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".ebuild") {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	healthWrite(f.t, filepath.Join(dir, fmt.Sprintf("tool-%d.ebuild", v)), gitBase+extra)
	f.git("add", "-A")
	f.git("commit", "-qm", fmt.Sprint(v))
	return f.git("rev-parse", "HEAD")
}

func (f gitFixture) preview(code int, args ...string) gitPreview {
	f.t.Helper()
	*jsonOutput = true
	var out, stderr bytes.Buffer
	got := runGitRescue(f.t.Context(), args, &out, &stderr)
	if got != code {
		f.t.Fatalf("got %d expected %d: %s %s", got, code, out.String(), stderr.String())
	}
	var p gitPreview
	if code != 2 {
		if err := json.Unmarshal(out.Bytes(), &p); err != nil {
			f.t.Fatal(err, out.String())
		}
		if p.Schema != "arise.rescue-history.v1" || p.Steps == nil || code == 1 && len(p.Steps) > 0 {
			f.t.Fatalf("%+v", p)
		}
	}
	return p
}

func TestGitRescueStages(t *testing.T) {
	f := gitTestFixture(t)
	healthWrite(t, filepath.Join(f.dist, "mid.tar"), "data")
	manifest := fmt.Sprintf("DIST mid.tar 4 SHA256 %x\n", sha256.Sum256([]byte("data")))
	healthWrite(t, filepath.Join(f.repo, "cat/tool/Manifest"), manifest)
	mid := f.commit(2, "SRC_URI=\"https://example.org/mid.tar\"\n")
	head := f.commit(3, "BDEPEND=\">=cat/tool-2\"\n")
	healthWrite(t, filepath.Join(f.repo, "notes"), "untracked local edits")
	healthWrite(t, filepath.Join(f.repo, "licenses/MIT"), "local edit")
	status := f.git("status", "--porcelain")
	p := f.preview(0, "=cat/tool-3")
	if p.Status != "staged" || len(p.Steps) != 2 || p.Search.Visited != 2 || p.DirectProblem == "" || p.Steps[0].Target != "=cat/tool-2::gentoo" || p.Steps[0].Inputs.Commit != mid || p.Steps[1].Inputs.Commit != head {
		t.Fatalf("%+v", p)
	}
	in := p.Steps[0].Inputs
	if !slices.Equal(in.Distfiles, []string{"mid.tar"}) || len(in.EclassTree) != 40 || len(in.ProfilesTree) != 40 || len(in.PackageTree) != 40 || len(in.Ebuild) != 64 || len(in.Manifest) != 64 {
		t.Fatalf("%+v", in)
	}
	if f.git("status", "--porcelain") != status || f.git("rev-parse", "HEAD") != head || f.git("branch", "--show-current") != "master" {
		t.Fatal("changed active repository")
	}
	if _, err := os.Stat(filepath.Join(f.root, "var/db/pkg/cat/tool-2")); !os.IsNotExist(err) {
		t.Fatal("mutated installed inventory")
	}
	if !strings.Contains(p.text(), mid) || !strings.Contains(p.text(), head) {
		t.Fatal(p.text())
	}
	if p = f.preview(1, "--commits", "1", "=cat/tool-3"); p.Search.Stop != "commit-limit" {
		t.Fatal(p)
	}
	healthWrite(t, filepath.Join(f.dist, "mid.tar"), "oops")
	if p = f.preview(1, "=cat/tool-3"); !strings.Contains(p.text(), "digest mismatch") {
		t.Fatal(p)
	}
	if err := os.Remove(filepath.Join(f.dist, "mid.tar")); err != nil {
		t.Fatal(err)
	}
	if p = f.preview(1, "=cat/tool-3"); !strings.Contains(p.text(), "mid.tar") {
		t.Fatal(p)
	}
	healthWrite(t, filepath.Join(f.repo, ".git/shallow"), head+"\n")
	if p = f.preview(1, "=cat/tool-3"); p.Search.Stop != "shallow" || !p.Search.Shallow || p.Search.Visited != 1 {
		t.Fatal(p)
	}
	if !strings.Contains(p.text(), "arise rescue history --fetch =cat/tool-3") {
		t.Fatal(p.text())
	}
	if p = f.preview(1, "--fetch", "--commits", "1", "=cat/tool-3"); p.Search.Stop != "commit-limit" || p.Search.Fetch != nil {
		t.Fatal(p)
	}
	if p = f.preview(1, "--fetch", "=cat/tool-3"); p.Status != "error" || !strings.Contains(p.text(), "--repo-url") {
		t.Fatal(p)
	}
}

func TestGitRescueRefusesDeadEnds(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "")
	f.commit(3, "BDEPEND=\">=cat/tool-2 cat/missing\"\n")
	p := f.preview(1, "=cat/tool-3")
	if !strings.Contains(p.text(), "Return from cat/tool-2 to HEAD failed") {
		t.Fatal(p)
	}
	f.commit(3, "# direct\n")
	if p = f.preview(0, "--fetch", "=cat/tool-3"); p.Search.Fetch != nil {
		t.Fatal("contacted a remote for a direct upgrade")
	}
	if p = f.preview(0, "=cat/tool-3::gentoo"); p.Status != "direct" || len(p.Steps) != 1 || p.Search.Visited != 1 {
		t.Fatal(p)
	}
	healthWrite(t, filepath.Join(f.repo, "cat/tool/tool-3.ebuild"), gitBase+"RDEPEND=\"cat/missing\"\n")
	if p = f.preview(1, "=cat/tool-3"); !strings.Contains(p.text(), "differs from HEAD") {
		t.Fatal(p)
	}
	for _, args := range [][]string{{"cat/tool"}, {"=cat/tool-3[foo]"}, {"--commits", "0", "=cat/tool-3"}, {"--timeout", "0s", "=cat/tool-3"}, {"--commits", "10001", "=cat/tool-3"}} {
		f.preview(2, args...)
	}
	p = f.preview(1, "--timeout", "1ns", "=cat/tool-3")
	if p.Search.Stop != "time-limit" {
		t.Fatal(p)
	}
}

func TestGitRescuePinnedCache(t *testing.T) {
	f := gitTestFixture(t)
	marker := filepath.Join(f.root, "must-not-execute")
	extra := "inherit local\ntouch " + marker + "\n"
	entry := fmt.Sprintf("EAPI=8\nSLOT=0\nKEYWORDS=amd64\nLICENSE=MIT\nINHERIT=local\n_eclasses_=local\t%s\n_md5_=%s\n", metadata.SourceDigest([]byte("# pinned\n")), metadata.SourceDigest([]byte(gitBase+extra)))
	healthWrite(t, filepath.Join(f.repo, "metadata/md5-cache/cat/tool-2"), entry)
	f.commit(2, extra)
	f.commit(3, "DEPEND=\">=cat/tool-2\"\n")
	p := f.preview(0, "=cat/tool-3")
	if len(p.Steps) != 2 || len(p.Steps[0].Inputs.Cache) != 64 || len(p.Steps[0].Inputs.Eclasses["local"]) != 64 {
		t.Fatal(p)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("executed repository text")
	}
	healthWrite(t, filepath.Join(f.repo, "eclass/local.eclass"), "# changed\n")
	f.commit(2, extra)
	if p := f.preview(1, "=cat/tool-2"); !strings.Contains(p.text(), "stale cached eclass") {
		t.Fatal(p)
	}
	f.commit(2, extra+"# changed\n")
	if p := f.preview(1, "=cat/tool-2"); !strings.Contains(p.text(), "stale ebuild cache") {
		t.Fatal(p)
	}
}

func TestGitRescueCurrentPolicy(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "")
	f.commit(3, "BDEPEND=\">=cat/tool-2\"\n")
	healthWrite(t, filepath.Join(f.root, "etc/portage/package.mask"), "=cat/tool-2\n")
	p := f.preview(1, "=cat/tool-3")
	if !strings.Contains(p.text(), "package.mask") || strings.Contains(p.text(), "mkdir -p") {
		t.Fatal(p)
	}
	if p := f.preview(1, "=cat/tool-3::other"); !strings.Contains(p.text(), "does not match HEAD") {
		t.Fatal(p)
	}
}

func TestGitRescueRejectsUntrustedInputs(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "inherit local\n")
	if p := f.preview(1, "=cat/tool-2"); !strings.Contains(p.text(), "committed md5-cache") {
		t.Fatal(p)
	}
	if err := os.Symlink("tool-2.ebuild", filepath.Join(f.repo, "cat/tool/tool-3.ebuild")); err != nil {
		t.Fatal(err)
	}
	f.git("add", "-A")
	f.git("commit", "-qm", "symlink")
	if p := f.preview(1, "=cat/tool-3"); !strings.Contains(p.text(), "regular blob") {
		t.Fatal(p)
	}
}

func TestGitRescueLongerChain(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "")
	f.commit(3, "BDEPEND=\">=cat/tool-2\"\n")
	f.commit(4, "BDEPEND=\">=cat/tool-3\"\n")
	if p := f.preview(0, "=cat/tool-4"); len(p.Steps) != 3 || p.StageLimit != 3 {
		t.Fatal(p)
	}
	ctx := withEffort(context.Background(), deepSearch)
	target, err := atom.ParsePackageAtom("=cat/tool-4")
	if err != nil {
		t.Fatal(err)
	}
	normal, err := previewGitUpgrade(withEffort(t.Context(), normalSearch), target, 10, time.Minute, nil)
	if err != nil || len(normal.Steps) != 0 || normal.StageLimit != 2 {
		t.Fatal(normal, err)
	}
	p, err := previewGitUpgrade(ctx, target, 10, time.Minute, nil)
	if err != nil || len(p.Steps) != 3 || p.Steps[0].Target != "=cat/tool-2::gentoo" || p.Steps[1].Target != "=cat/tool-3::gentoo" {
		t.Fatal(p, err)
	}
}

func TestGitRescuePrefersFewerInstalls(t *testing.T) {
	f := gitTestFixture(t)
	short := f.commit(3, "")
	f.commit(2, "")
	shared := f.commit(4, "BDEPEND=\">=cat/tool-3\"\n")
	head := f.commit(5, "BDEPEND=\">=cat/tool-4\"\n")
	// A backport leaves 2 newer in Git than 3. Trying that branch first
	// finds 2 -> 3 -> 4 -> 5 before the shorter 3 -> 4 -> 5.
	target, err := atom.ParsePackageAtom("=cat/tool-5")
	if err != nil {
		t.Fatal(err)
	}
	for _, effort := range []effortBudget{deepSearch, exhaustiveSearch} {
		p, err := previewGitUpgrade(withEffort(t.Context(), effort), target, 10, time.Minute, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Steps) != 3 || p.Steps[0].Inputs.Commit != short || p.Steps[1].Inputs.Commit != shared || p.Steps[2].Inputs.Commit != head {
			t.Fatalf("%s chose %+v", effort.name, p)
		}
	}
}

func TestGitRescueLimitsLongPaths(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "")
	for version := 3; version <= 7; version++ {
		f.commit(version, fmt.Sprintf("BDEPEND=\">=cat/tool-%d\"\n", version-1))
		if version == 6 || version == 7 {
			target, err := atom.ParsePackageAtom(fmt.Sprintf("=cat/tool-%d", version))
			if err != nil {
				t.Fatal(err)
			}
			p, err := previewGitUpgrade(withEffort(t.Context(), exhaustiveSearch), target, 10, time.Minute, nil)
			if err != nil {
				t.Fatal(err)
			}
			if version == 7 {
				if len(p.Steps) != 0 || p.Status != "no-path" {
					t.Fatal("returned a partial or over-budget route", p)
				}
				continue
			}
			if len(p.Steps) != 5 {
				t.Fatal("expected all five stages", p)
			}
			for i, step := range p.Steps {
				if step.Target != fmt.Sprintf("=cat/tool-%d::gentoo", i+2) {
					t.Fatal("unexpected stage", step)
				}
			}
		}
	}
}

func TestGitRescueExactBootstrap(t *testing.T) {
	f := gitTestFixture(t)
	f.commit(2, "")
	f.commit(3, "BDEPEND=\"=cat/tool-2\"\n")
	p := f.preview(0, "=cat/tool-3")
	if len(p.Steps) != 2 || p.Steps[0].Target != "=cat/tool-2::gentoo" {
		t.Fatal(p)
	}
}
