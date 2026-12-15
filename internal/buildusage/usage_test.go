package buildusage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheIsScopedAndReplaceable(t *testing.T) {
	path := t.TempDir()
	r, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s := Sample{Package: "dev-lang/go", CPV: "dev-lang/go-1", Repository: "gentoo", Peak: Cost{543, 2000}}
	if Load(r, s.Package, s.Repository) != (Cost{}) {
		t.Fatal("new root has history")
	}
	if _, err := r.Stat("var"); !os.IsNotExist(err) {
		t.Fatal("preview wrote cache")
	}
	for i := range 2 {
		s.Peak.MemoryMiB += int64(i)
		if err := Save(path, s); err != nil {
			t.Fatal(err)
		}
		if Load(r, s.Package, "other") != (Cost{}) || Load(r, s.Package, s.Repository) != s.Peak {
			t.Fatal("incorrect repository selection")
		}
	}
	file := filename(s.Package, s.Repository)
	for _, invalid := range []string{"{", strings.Repeat("x", 4100), `{"package":"other","repository":"gentoo","peak":{"memory_mib":1,"millicpu":1}}`, `{"package":"dev-lang/go","repository":"gentoo","peak":{"memory_mib":-1,"millicpu":1}}`} {
		if err := r.WriteFile(file, []byte(invalid), 0644); err != nil {
			t.Fatal(err)
		}
		if Load(r, s.Package, s.Repository) != (Cost{}) {
			t.Fatal("bad cache accepted")
		}
	}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename(file, file+".other"); err != nil {
		t.Fatal(err)
	}
	if err := r.Symlink(filepath.Base(file)+".other", file); err != nil {
		t.Fatal(err)
	}
	if Load(r, s.Package, s.Repository) != (Cost{}) {
		t.Fatal("followed symlink")
	}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stat(file + ".other"); err != nil {
		t.Fatal(err)
	}
}

func TestUsageLimitsAndHierarchy(t *testing.T) {
	if CheckLimits(true, -1, 1) == nil || CheckLimits(false, 1, 0) == nil || CheckLimits(true, 0, 1<<40) == nil {
		t.Fatal("invalid budget accepted")
	}
	if Budget(256, 3) != (Cost{256, 3000}) {
		t.Fatal("explicit budget")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a/b"), 0755); err != nil {
		t.Fatal(err)
	}
	for dir, val := range map[string]string{"": "max", "a": "536870912", "a/b": "1073741824"} {
		if err := os.WriteFile(filepath.Join(root, dir, "memory.max"), []byte(val), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if hierarchyLimit(root, "a/b", 4096) != 512 || hierarchyLimit(root, "a/b", 256) != 256 {
		t.Fatal("ancestor limit ignored")
	}
}

func TestMeasurePhaseAndIgnoreFailures(t *testing.T) {
	if Monitor(0, nil) != nil {
		t.Fatal("unexpected sampling")
	}
	var peak Cost
	for _, code := range []string{"exit 1", "exit 0"} {
		cmd := exec.Command("sh", "-c", code)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		finish := Monitor(cmd.Process.Pid, peak.Observe)
		err := cmd.Wait()
		finish(cmd.ProcessState)
		if (err == nil) != peak.valid() {
			t.Fatal(code, err, peak)
		}
	}
	peak.Observe(Cost{1, 4000})
	if peak.MemoryMiB == 0 || peak.MilliCPU != 4000 {
		t.Fatal(peak)
	}
}

func TestSaveRejectsRedirectedDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "other"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "var")); err != nil {
		t.Fatal(err)
	}
	if err := Save(root, Sample{Package: "cat/pkg", Peak: Cost{1, 100}}); err == nil {
		t.Fatal("followed redirected cache parent")
	}
	if _, err := os.Stat(filepath.Join(root, "other/cache")); !os.IsNotExist(err) {
		t.Fatal("created redirected cache")
	}
}
