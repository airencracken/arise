package launchers

import (
	"context"
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/vdb"
)

func bootstrapFixture(t *testing.T) (*os.Root, []vdb.Package) {
	t.Helper()
	root := t.TempDir()
	py := vdb.Package{Category: "dev-lang", Package: "python", Version: "3.11.1", Slot: "3.11"}
	pm := vdb.Package{Category: "sys-apps", Package: "portage", Version: "3"}
	write := func(owner *vdb.Package, path string) {
		t.Helper()
		name := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		data := []byte("fixture " + path)
		if err := os.WriteFile(name, data, 0755); err != nil {
			t.Fatal(err)
		}
		owner.Contents += fmt.Sprintf("obj %s %x 0\n", path, md5.Sum(data))
	}
	write(&py, "/usr/bin/python3.11")
	write(&py, "/usr/lib/python3.11/encodings/__init__.py")
	write(&py, "/usr/lib64/libpython3.11.so.1.0")
	write(&pm, "/usr/lib/python3.11/site-packages/portage/__init__.py")
	write(&pm, "/usr/lib/python3.11/site-packages/_emerge/main.py")
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tree.Close() })
	return tree, []vdb.Package{py, pm}
}

func TestBootstrapSurvivingInterpreter(t *testing.T) {
	tree, pkgs := bootstrapFixture(t)
	b, err := ProbeBootstrap(tree, pkgs, "")
	if err != nil || b.Interpreter != "/usr/bin/python3.11" || b.Library != "" || b.Directory != "" {
		t.Fatalf("%+v %v", b, err)
	}
	parent := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := create(ctx, b, parent); err == nil {
		t.Fatal("ignored cancellation")
	}
	out, err := create(t.Context(), b, parent)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out.Directory)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("unsafe permissions: %v %v", info, err)
	}
	target, err := os.Readlink(filepath.Join(out.Directory, "python3"))
	if err != nil || target != b.Interpreter {
		t.Fatalf("link: %q %v", target, err)
	}
	wrapper, err := os.ReadFile(filepath.Join(out.Directory, "emerge"))
	if err != nil || !strings.HasPrefix(string(wrapper), "#!"+out.Directory+"/python3 -I\n") {
		t.Fatalf("wrapper: %s %v", wrapper, err)
	}
}

func TestBootstrapNeedsMatchingLibraryAndModules(t *testing.T) {
	tree, pkgs := bootstrapFixture(t)
	if err := tree.Remove("usr/bin/python3.11"); err != nil {
		t.Fatal(err)
	}
	b, err := ProbeBootstrap(tree, pkgs, "3.11")
	if err != nil || b.Interpreter != "" || b.Library != "/usr/lib64/libpython3.11.so.1.0" {
		t.Fatalf("%+v %v", b, err)
	}
	for _, slot := range []string{"3.10", "3.11/../../bin", "3.11 -c", "3.11\n"} {
		if _, err := ProbeBootstrap(tree, pkgs, slot); err == nil {
			t.Fatalf("accepted %q", slot)
		}
	}
	for _, path := range []string{"usr/lib64/libpython3.11.so.1.0", "usr/lib/python3.11/encodings/__init__.py", "usr/lib/python3.11/site-packages/_emerge/main.py", "usr/lib/python3.11/site-packages/portage/__init__.py"} {
		data, err := tree.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := tree.WriteFile(path, []byte("changed"), 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := ProbeBootstrap(tree, pkgs, ""); err == nil {
			t.Fatalf("ignored changes to %s", path)
		}
		if err := tree.WriteFile(path, data, 0755); err != nil {
			t.Fatal(err)
		}
	}
	pkgs[1].Contents = strings.ReplaceAll(pkgs[1].Contents, "python3.11", "python3.10")
	if _, err := ProbeBootstrap(tree, pkgs, ""); err == nil {
		t.Fatal("mixed interpreter and modules across slots")
	}
}

func TestBootstrapBuildFailureLeavesNoTemporaryFiles(t *testing.T) {
	parent := t.TempDir()
	b := Bootstrap{Python: "3.11", Library: filepath.Join(parent, "missing.so")}
	if _, err := create(t.Context(), b, parent); err == nil {
		t.Fatal("created driver without a library")
	}
	files, err := os.ReadDir(parent)
	if err != nil || len(files) != 0 {
		t.Fatalf("failed build left files %v, error %v", files, err)
	}
}
