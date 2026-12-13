package phaseproto

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildPathUsesOrderedLiteralRootPath(t *testing.T) {
	t.Setenv("PATH", "/should-not-inherit")
	const base = "/usr/sbin:/usr/bin:/sbin:/bin"
	const profile = "export PATH='/wrong'\nexport ROOTPATH='/usr/bin:/usr/lib/llvm/23/bin::/usr/lib/llvm/22/bin:/usr/lib/llvm/23/bin:/unsafe:./bin:/opt/../bin:/opt/$(cmd)'\n"
	trusted := func(path string) bool { return path != "/unsafe" }
	want := base + ":/usr/lib/llvm/23/bin:/usr/lib/llvm/22/bin"
	if got := buildPath(profile, trusted); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, bad := range []string{"", "export PATH=/bin:/wrong", "export ROOTPATH='/unfinished:/unexpected", "export ROOTPATH=$(touch /tmp/ignored)", "export ROOTPATH=.:/tmp/../bin:relative"} {
		if got := buildPath(bad, trusted); got != base {
			t.Errorf("%q produced %q", bad, got)
		}
	}
}

func TestWorkerPathRejectsUntrustedTrees(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "bin")
	if err := os.Mkdir(child, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if trustedBuildDir(child) {
		t.Fatal("accepted a writable parent")
	}
	if trustedBuildDir(filepath.Join(dir, "absent")) {
		t.Fatal("accepted missing directory")
	}
}

func TestWorkerPathKeepsInstalledSnapshotsAndMetadataIsolated(t *testing.T) {
	t.Setenv("PATH", "/should-not-inherit")
	for _, req := range []Request{{Command: "metadata"}, {Command: "run_phase", Phase: "pkg_prerm", Environment: "installed.environment"}} {
		if path := workerPath(req); path != "/usr/sbin:/usr/bin:/sbin:/bin" {
			t.Errorf("path for %s = %s", req.Command, path)
		}
	}
}
