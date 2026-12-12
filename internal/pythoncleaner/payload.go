package pythoncleaner

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

// InspectPayload checks files the installed build actually supplied. Old and
// minimal Python builds need not ship every optional standard library module.
// A nil target list includes inactive slots for offline rescue inspection.
func InspectPayload(tree *os.Root, pkg vdb.Package, targets []string) []Reason {
	interpreter := pkg.CP() == "dev-lang/python"
	if !interpreter && !strings.Contains(pkg.Contents, "site-packages/") {
		return nil
	}
	var problems []Reason
	for line := range strings.SplitSeq(pkg.Contents, "\n") {
		if !strings.HasPrefix(line, "obj /usr/lib") || !interpreter && !strings.Contains(line, ".so") {
			continue
		}
		entry, ok := contents.ParseLine(line)
		if !ok || filepath.Clean(entry.Path) != entry.Path {
			continue
		}
		target, kind := runtimeFile(entry.Path, interpreter)
		if target == "" || targets != nil && !contains(targets, target) {
			continue
		}
		if err := checkFile(tree, entry.Path, strings.HasSuffix(entry.Path, ".so")); err != nil {
			problems = append(problems, Reason{Kind: kind, Target: target, Evidence: fmt.Sprintf("%s (%v)", entry.Path, err)})
		}
	}
	return problems
}

func runtimeFile(path string, interpreter bool) (string, string) {
	if !interpreter {
		if !strings.HasSuffix(path, ".so") {
			return "", ""
		}
		target, _, ok := nativeModuleFromPath(path)
		if ok {
			return target, "damaged-native-extension"
		}
		return "", ""
	}
	match := pythonPathRE.FindStringSubmatch(path)
	if len(match) == 0 || !strings.HasPrefix(path, match[0]) {
		return "", ""
	}
	rel := strings.TrimPrefix(path, match[0])
	switch rel {
	case "os.py", "site.py", "ssl.py", "json/__init__.py", "encodings/__init__.py", "sysconfig.py", "importlib/__init__.py", "hashlib.py", "subprocess.py", "sqlite3/__init__.py", "ctypes/__init__.py":
	default:
		if !strings.HasPrefix(rel, "lib-dynload/") || !strings.HasSuffix(rel, ".so") {
			return "", ""
		}
	}
	return versionTarget(match[1]), "damaged-stdlib"
}

func checkFile(tree *os.Root, path string, native bool) error {
	f, err := tree.OpenFile(strings.TrimPrefix(path, "/"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("expected nonempty regular file")
	}
	if native {
		var header [52]byte
		if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:4]) != "\x7fELF" || header[4] == 2 && info.Size() < 64 {
			return fmt.Errorf("missing or truncated ELF header")
		}
	}
	return nil
}
