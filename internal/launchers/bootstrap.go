package launchers

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

// Bootstrap describes a private replacement for the entry points only.
// It is deliberately separate from restoring VDB-owned files.
type Bootstrap struct {
	Schema      int    `json:"schema"`
	Operation   string `json:"operation"`
	Python      string `json:"python"`
	Portage     string `json:"portage"`
	Interpreter string `json:"interpreter,omitempty"`
	Library     string `json:"library,omitempty"`
	Directory   string `json:"directory,omitempty"`
}

// ProbeBootstrap never executes code. Match both Portage imports and the
// standard library to the same installed minor before considering a driver.
func ProbeBootstrap(tree *os.Root, pkgs []vdb.Package, requested string) (Bootstrap, error) {
	if requested != "" && !minor.MatchString(requested) {
		return Bootstrap{}, fmt.Errorf("use a Python minor such as --python 3.11")
	}
	var candidates []Bootstrap
	var failures []error
	for _, pkg := range pkgs {
		if pkg.CP() != "dev-lang/python" || !minor.MatchString(pkg.Slot) || requested != "" && requested != pkg.Slot {
			continue
		}
		// Py_BytesMain is available in the supported CPython 3.8+ slots.
		n, err := strconv.Atoi(pkg.Slot[2:])
		if err != nil || n < 8 {
			continue
		}
		b, err := probeSlot(tree, pkgs, pkg)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", pkg.CPV(), err))
			continue
		}
		candidates = append(candidates, b)
	}
	if len(candidates) == 0 {
		return Bootstrap{}, errors.Join(append([]error{fmt.Errorf("no matching Python 3.8+ and Portage installation")}, failures...)...)
	}
	// Prefer a usable interpreter, then the most recent compatible minor.
	slices.SortStableFunc(candidates, func(a, b Bootstrap) int {
		if (a.Library == "") != (b.Library == "") {
			if a.Library == "" {
				return -1
			}
			return 1
		}
		x, _ := strconv.Atoi(a.Python[2:])
		y, _ := strconv.Atoi(b.Python[2:])
		return y - x
	})
	return candidates[0], nil
}

func probeSlot(tree *os.Root, pkgs []vdb.Package, py vdb.Package) (Bootstrap, error) {
	base := "/usr/lib/python" + py.Slot + "/"
	b := Bootstrap{Schema: 1, Operation: "rescue-bootstrap", Python: py.Slot}
	for _, pkg := range pkgs {
		if pkg.CP() != "sys-apps/portage" {
			continue
		}
		if matchingFile(tree, pkg, base+"site-packages/portage/__init__.py", false) && matchingFile(tree, pkg, base+"site-packages/_emerge/main.py", false) {
			b.Portage = pkg.CPV()
			break
		}
	}
	if b.Portage == "" {
		return b, fmt.Errorf("missing or changed Portage modules under %ssite-packages", base)
	}
	if !matchingFile(tree, py, base+"encodings/__init__.py", false) {
		return b, fmt.Errorf("missing or changed standard library under %s", base)
	}
	if path := "/usr/bin/python" + py.Slot; matchingFile(tree, py, path, true) {
		b.Interpreter = path
		return b, nil
	}
	for _, lib := range []string{"/usr/lib64/", "/usr/lib/"} {
		path := lib + "libpython" + py.Slot + ".so.1.0"
		if matchingFile(tree, py, path, false) {
			b.Library = path
			return b, nil
		}
	}
	return b, fmt.Errorf("neither a matching Python executable nor a matching shared library remains")
}

func matchingFile(tree *os.Root, pkg vdb.Package, path string, program bool) bool {
	var digest string
	for line := range strings.SplitSeq(pkg.Contents, "\n") {
		if !strings.Contains(line, path) {
			continue
		}
		e, ok := contents.ParseLine(line)
		if !ok || e.Path != path {
			continue
		}
		if e.Type != "obj" || !contents.ValidDigest(e.MD5) || digest != "" {
			return false
		}
		digest = e.MD5
	}
	if digest == "" || checkParents(tree, path) != nil {
		return false
	}
	name := strings.TrimPrefix(path, "/")
	info, err := tree.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxFile || program && !executable(info) {
		return false
	}
	f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return false
	}
	h := md5.New()
	n, err := io.Copy(h, io.LimitReader(f, maxFile+1))
	return err == nil && n == info.Size() && strings.EqualFold(fmt.Sprintf("%x", h.Sum(nil)), digest)
}

const driver = `extern int Py_BytesMain(int, char **);
int main(int argc, char **argv) {
	return Py_BytesMain(argc, argv);
}
`

// CreateBootstrap uses only the running system. Reprobe instead of accepting
// arbitrary filenames in a saved preview. A failed build leaves no kit.
func CreateBootstrap(ctx context.Context, pkgs []vdb.Package, requested string) (Bootstrap, error) {
	tree, err := os.OpenRoot("/")
	if err != nil {
		return Bootstrap{}, err
	}
	defer tree.Close()
	b, err := ProbeBootstrap(tree, pkgs, requested)
	if err != nil {
		return Bootstrap{}, err
	}
	return create(ctx, b, "/var/tmp")
}

func create(ctx context.Context, b Bootstrap, parent string) (Bootstrap, error) {
	if err := ctx.Err(); err != nil {
		return b, err
	}
	dir, err := os.MkdirTemp(parent, "arise-python-")
	if err != nil {
		return b, err
	}
	defer func() {
		if b.Directory == "" {
			os.RemoveAll(dir)
		}
	}()
	python := filepath.Join(dir, "python3")
	if b.Interpreter != "" {
		if err := os.Symlink(b.Interpreter, python); err != nil {
			return b, err
		}
	} else {
		cmd := exec.CommandContext(ctx, "/usr/bin/cc", "-x", "c", "-", "-x", "none", b.Library, "-o", python)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		cmd.Stdin = strings.NewReader(driver)
		if out, err := cmd.CombinedOutput(); err != nil {
			return b, fmt.Errorf("cannot build a temporary interpreter with /usr/bin/cc: %w (%q)", err, out)
		}
	}
	// Isolated mode excludes the working directory and user site packages.
	wrapper := "#!" + python + " -I\nimport sys\nsys.dont_write_bytecode = True\nfrom _emerge.main import emerge_main\nraise SystemExit(emerge_main())\n"
	if err := os.WriteFile(filepath.Join(dir, "emerge"), []byte(wrapper), 0700); err != nil {
		return b, err
	}
	b.Directory = dir
	return b, nil
}
