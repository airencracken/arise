package llvmtargets

import (
	"bufio"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// A static driver or one that delegates registration to another library
// cannot be checked by inspecting direct imports.
var ErrIndirect = errors.New("cannot verify target registration without direct libLLVM linkage")

// TargetMismatch means inspection succeeded and found missing backends.
// Unreadable files and indirect drivers require a separate investigation.
type TargetMismatch struct {
	Path    string
	Missing []string
}

func (e *TargetMismatch) Error() string {
	if len(e.Missing) == 0 {
		return e.Path + " shows no LLVM targets"
	}
	return e.Path + " lacks enabled LLVM targets " + strings.Join(e.Missing, ", ")
}

// Check compares the actual backend list with the enabled flags. Extra targets
// are allowed, e.g. Clang may use an LLVM built for additional architectures.
func Check(root, name, slot string, use []string) error {
	major, _, _ := strings.Cut(slot, "/")
	if n, err := strconv.Atoi(major); err != nil || n < 1 || strconv.Itoa(n) != major {
		return fmt.Errorf("invalid LLVM slot %q", slot)
	}
	base := "usr/lib/llvm/" + major
	path := base + "/include/llvm/Config/Targets.def"
	if name == "clang" {
		path = base + "/bin/clang-" + major
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := r.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	var built map[string]bool
	if name == "clang" {
		built, err = driverTargets(f)
	} else {
		built, err = headerTargets(f)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(built) == 0 {
		return &TargetMismatch{Path: path}
	}
	var missing []string
	for _, flag := range use {
		if target, ok := strings.CutPrefix(flag, prefix); ok && !built[target] {
			missing = append(missing, target)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return &TargetMismatch{Path: path, Missing: missing}
	}
	return nil
}

func headerTargets(f *os.File) (map[string]bool, error) {
	// Targets.def is a small generated list of LLVM_TARGET(Name) invocations.
	const limit = 1 << 20
	reader := &io.LimitedReader{R: f, N: limit}
	s := bufio.NewScanner(reader)
	found := map[string]bool{}
	for s.Scan() {
		line, ok := strings.CutPrefix(strings.TrimSpace(s.Text()), "LLVM_TARGET(")
		if !ok {
			continue
		}
		target, ok := strings.CutSuffix(line, ")")
		if !ok || target == "" {
			return nil, fmt.Errorf("invalid LLVM_TARGET declaration")
		}
		found[target] = true
	}
	if reader.N == 0 {
		return nil, fmt.Errorf("oversized LLVM target list")
	}
	return found, s.Err()
}

func driverTargets(f *os.File) (map[string]bool, error) {
	file, err := elf.NewFile(f)
	if err != nil {
		return nil, err
	}
	libs, err := file.ImportedLibraries()
	if err != nil {
		return nil, err
	}
	direct := slices.ContainsFunc(libs, func(lib string) bool {
		return strings.HasPrefix(lib, "libLLVM.so") || strings.HasPrefix(lib, "libLLVM-")
	})
	if !direct {
		return nil, ErrIndirect
	}
	symbols, err := file.DynamicSymbols()
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, sym := range symbols {
		if sym.Section != elf.SHN_UNDEF {
			continue
		}
		rest, ok := strings.CutPrefix(sym.Name, "LLVMInitialize")
		if !ok {
			continue
		}
		if name, ok := strings.CutSuffix(rest, "TargetInfo"); ok && name != "" {
			found[name] = true
		}
	}
	return found, nil
}

// ValidateImage runs before source package publication and before binary
// installation. Leave nonstandard, indirectly linked drivers to doctor.
func ValidateImage(root, category, name string, metadata map[string]string) error {
	if !Applies(category, name) {
		return nil
	}
	use := strings.Fields(metadata["USE"])
	if !slices.ContainsFunc(use, func(s string) bool { return strings.HasPrefix(s, prefix) }) {
		for _, decl := range strings.Fields(metadata["IUSE"]) {
			if strings.HasPrefix(strings.TrimLeft(decl, "+-"), prefix) {
				return fmt.Errorf("refusing %s/%s image with no enabled LLVM targets", category, metadata["PF"])
			}
		}
		return nil
	}
	err := Check(root, name, metadata["SLOT"], use)
	if err != nil && !errors.Is(err, ErrIndirect) {
		return fmt.Errorf("refusing %s/%s image: %w", category, metadata["PF"], err)
	}
	return nil
}
