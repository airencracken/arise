package launchers

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/vdb"
)

const (
	script = "usr/lib/python-exec/python-exec2"
	body   = "#!/bin/sh\nexit 77\n"
)

func fixture(t *testing.T) (*os.Root, string, []vdb.Package) {
	t.Helper()
	root, src := t.TempDir(), t.TempDir()
	for _, base := range []string{root, src} {
		for _, dir := range []string{"usr/bin", "usr/lib/python-exec", "usr/lib/python-exec/python3.11"} {
			if err := os.MkdirAll(filepath.Join(base, dir), 0755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(src, script), []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tree.Close() })
	return tree, src, []vdb.Package{
		{Category: "sys-apps", Package: "portage", Version: "3", Contents: "sym /usr/bin/emerge -> ../lib/python-exec/python-exec2 15\n"},
		{Category: "dev-lang", Package: "python-exec", Version: "2", Contents: fmt.Sprintf("obj /%s %x 35\n", script, md5.Sum([]byte(body)))},
	}
}

func TestRestoreAndRepeat(t *testing.T) {
	tree, src, pkgs := fixture(t)
	p, err := Build(tree, src, pkgs)
	if err != nil || p.Digest == "" || len(p.Actions) != 2 || len(p.Blocked) > 0 {
		t.Fatalf("%+v %v", p, err)
	}
	data, err := json.Marshal(p)
	if err != nil || strings.Contains(string(data), "exit 77") {
		t.Fatalf("unexpected JSON %s: %v", data, err)
	}
	if _, err := tree.Lstat(script); !os.IsNotExist(err) {
		t.Fatal("preview changed root")
	}
	if _, err := Restore(t.Context(), tree, src, pkgs, "wrong"); err == nil {
		t.Fatal("bad approval accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Restore(ctx, tree, src, pkgs, p.Digest); err == nil {
		t.Fatal("ignored cancellation")
	}
	done, err := Restore(t.Context(), tree, src, pkgs, p.Digest)
	if err != nil || done.Restored != 2 {
		t.Fatalf("restore: %+v %v", done, err)
	}
	data, err = tree.ReadFile("usr/bin/emerge")
	if err != nil || string(data) != body {
		t.Fatalf("%s %v", data, err)
	}
	info, err := tree.Stat(script)
	if err != nil || info.Mode().Perm() != 0755 || info.ModTime().Unix() != 35 {
		t.Fatalf("bad mode or mtime: %v, %v", info, err)
	}
	if _, err := Restore(t.Context(), tree, src, pkgs, p.Digest); err == nil {
		t.Fatal("approval replayed")
	}
	if err := tree.Remove("usr/bin/emerge"); err != nil {
		t.Fatal(err)
	}
	p, err = Build(tree, "", pkgs)
	if err != nil || p.Digest == "" || len(p.Actions) != 1 {
		t.Fatalf("link-only preview: %+v %v", p, err)
	}
	if _, err := Restore(t.Context(), tree, "", pkgs, p.Digest); err != nil {
		t.Fatal(err)
	}
	if issues := Inspect(tree, pkgs); len(issues) != 0 {
		t.Fatal(issues)
	}
}

func TestRejectIncompleteOrChangedPlan(t *testing.T) {
	for _, scenario := range []string{"missing-source", "wrong-content", "symlink-source", "tampered-link", "changed-owner", "existing", "duplicate", "parent-link", "unrecorded-target"} {
		t.Run(scenario, func(t *testing.T) {
			tree, src, pkgs := fixture(t)
			original, err := Build(tree, src, pkgs)
			if err != nil || original.Digest == "" {
				t.Fatal(err)
			}
			switch scenario {
			case "missing-source":
				src = ""
			case "wrong-content":
				err = os.WriteFile(filepath.Join(src, script), []byte("different"), 0755)
			case "symlink-source":
				path := filepath.Join(src, script)
				if err = os.Rename(path, path+".old"); err == nil {
					err = os.Symlink("python-exec2.old", path)
				}
			case "tampered-link":
				pkgs[0].Contents = "sym /usr/bin/emerge -> ../../etc/passwd 15\n"
			case "changed-owner":
				pkgs[1].Version = "9"
			case "existing":
				err = tree.WriteFile(script, []byte("local edits"), 0755)
			case "duplicate":
				pkgs = append(pkgs, pkgs[1])
			case "parent-link":
				if err = tree.Rename("usr/lib", "usr/other"); err == nil {
					err = tree.Symlink("other", "usr/lib")
				}
			case "unrecorded-target":
				pkgs = pkgs[:1]
			}
			if err != nil {
				t.Fatal(err)
			}
			p, err := Build(tree, src, pkgs)
			if err != nil || p.Digest == original.Digest || (scenario != "changed-owner" && (p.Digest != "" || len(p.Blocked) == 0)) {
				t.Fatalf("%+v %v", p, err)
			}
			if _, err := Restore(t.Context(), tree, src, pkgs, original.Digest); err == nil {
				t.Fatal("stale approval accepted")
			}
			if _, err := tree.Lstat("usr/bin/emerge"); !os.IsNotExist(err) {
				t.Fatalf("link created: %v", err)
			}
			if scenario == "existing" {
				data, err := tree.ReadFile(script)
				if err != nil || string(data) != "local edits" {
					t.Fatal("existing file changed")
				}
			}
		})
	}
}

func TestScopeAndInterpreterChain(t *testing.T) {
	tree, src, _ := fixture(t)
	py := vdb.Package{Category: "dev-lang", Package: "python", Version: "3.11.7", Slot: "3.11"}
	py.Contents = fmt.Sprintf("obj /usr/bin/python3.11 %x 1\nsym /usr/lib/python-exec/python3.11/python3 -> ../../../bin/python3.11 2\nsym /usr/lib/python-exec/python3.11/python -> python3 3\nobj /usr/bin/python3.12 %x 4\nobj /etc/python-exec/python-exec.conf %x 5\n", md5.Sum([]byte(body)), md5.Sum([]byte(body)), md5.Sum([]byte(body)))
	if err := os.WriteFile(filepath.Join(src, "usr/bin/python3.11"), []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	pkgs := []vdb.Package{py}
	p, err := Build(tree, src, pkgs)
	if err != nil || len(p.Actions) != 3 || p.Digest == "" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := Restore(t.Context(), tree, src, pkgs, p.Digest); err != nil {
		t.Fatal(err)
	}
	if data, err := tree.ReadFile("usr/lib/python-exec/python3.11/python"); err != nil || string(data) != body {
		t.Fatalf("%s %v", data, err)
	}
}

func TestPublicationConflictRollsBackEarlierFiles(t *testing.T) {
	tree, src, pkgs := fixture(t)
	p, err := Build(tree, src, pkgs)
	if err != nil || len(p.Actions) != 2 {
		t.Fatal(err)
	}
	// Simulate a local replacement after the locked inventory was read.
	if err := tree.WriteFile("usr/bin/emerge", []byte("keep"), 0755); err != nil {
		t.Fatal(err)
	}
	got, err := restorePlan(t.Context(), tree, p, inventory(pkgs), p.Digest)
	if err == nil || got.Restored != 0 {
		t.Fatal("expected failed publication and rollback", got, err)
	}
	if _, err := tree.Lstat(script); !os.IsNotExist(err) {
		t.Fatal("partial restore", err)
	}
	if data, err := tree.ReadFile("usr/bin/emerge"); err != nil || string(data) != "keep" {
		t.Fatal("overwrote local file", err)
	}
}

func TestApprovalBoundToMountedTree(t *testing.T) {
	for _, swap := range []string{".", "usr/bin", "usr/lib/python-exec"} {
		t.Run(swap, func(t *testing.T) {
			tree, src, pkgs := fixture(t)
			plan, err := Build(tree, src, pkgs)
			if err != nil || plan.Digest == "" {
				t.Fatal(plan, err)
			}
			// A replacement root or separately mounted /usr can have the
			// same names, package records and missing paths.
			path := filepath.Join(tree.Name(), swap)
			previous := filepath.Join(filepath.Dir(path), filepath.Base(path)+".previous")
			if err := os.Rename(path, previous); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{"usr/bin", "usr/lib/python-exec"} {
				if err := os.MkdirAll(filepath.Join(tree.Name(), dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			next, err := os.OpenRoot(tree.Name())
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if _, err := Restore(t.Context(), next, src, pkgs, plan.Digest); err == nil {
				t.Fatal("approval reused on replacement filesystem")
			}
			if _, err := next.Lstat(script); !os.IsNotExist(err) {
				t.Fatal("wrote without fresh approval", err)
			}
			fresh, err := Build(next, src, pkgs)
			if err != nil || fresh.Digest == "" || fresh.Digest == plan.Digest {
				t.Fatal(fresh, err)
			}
			if _, err := Restore(t.Context(), next, src, pkgs, fresh.Digest); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLauncherRejectsForeignClaim(t *testing.T) {
	for _, path := range []string{"/usr/bin/emerge", "/bin/emerge"} {
		tree, src, pkgs := fixture(t)
		if err := tree.Symlink("usr/bin", "bin"); err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, vdb.Package{Category: "app-misc", Package: "other", Version: "1", Contents: "sym " + path + " -> local 0\n"})
		p, err := Build(tree, src, pkgs)
		if err == nil && (p.Digest != "" || len(p.Blocked) == 0) {
			t.Fatal("approved ambiguous owner", path)
		}
	}
}
