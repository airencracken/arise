package merge

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
)

// nativeNeededMetadata reads ELF dynamic sections without executing target
// binaries or invoking host tools such as ldd/readelf/scanelf.
func nativeNeededMetadata(imageDir string) (string, string, error) {
	type record struct {
		path, arch, soname, runpath, abi string
		needed                           []string
	}
	var records []record
	err := filepath.WalkDir(imageDir, func(path string, entry fs.DirEntry, walkErr error) (err error) {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if err := validateImageType(path, entry.Type()); err != nil {
			return err
		}
		raw, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("open candidate ELF %s: %w", path, err)
		}
		// elf.NewFile borrows its ReaderAt. Release the descriptor on every
		// return from this visit, even for objects with no dynamic section.
		defer func() {
			if closeErr := raw.Close(); closeErr != nil && err == nil {
				err = fmt.Errorf("close candidate ELF %s: %w", path, closeErr)
			}
		}()
		var magic [4]byte
		if _, err := io.ReadFull(raw, magic[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				return nil
			}
			return fmt.Errorf("read candidate ELF %s: %w", path, err)
		}
		if string(magic[:]) != "\x7fELF" {
			return nil
		}
		file, err := elf.NewFile(raw)
		if err != nil {
			var format *elf.FormatError
			if errors.As(err, &format) {
				return nil
			}
			return fmt.Errorf("inspect ELF %s: %w", path, err)
		}
		needed, err := file.ImportedLibraries()
		if err != nil {
			return fmt.Errorf("read ELF dependencies %s: %w", path, err)
		}
		soname := firstDynamicString(file, elf.DT_SONAME)
		runpath := firstDynamicString(file, elf.DT_RUNPATH)
		if runpath == "" {
			runpath = firstDynamicString(file, elf.DT_RPATH)
		}
		relative, err := filepath.Rel(imageDir, path)
		if err != nil {
			return err
		}
		arch, abi := portageELFArch(file)
		records = append(records, record{path: filepath.Join("/", relative), arch: arch, abi: abi, soname: soname, runpath: runpath, needed: needed})
		return nil
	})
	if err != nil {
		return "", "", err
	}
	sort.Slice(records, func(i, j int) bool { return records[i].path < records[j].path })
	var legacy, elf2 []string
	for _, item := range records {
		deps := strings.Join(item.needed, ",")
		legacy = append(legacy, strings.TrimSpace(item.path+" "+deps))
		elf2 = append(elf2, strings.Join([]string{item.arch, item.path, item.soname, item.runpath, deps, item.abi}, ";"))
	}
	return strings.Join(legacy, "\n"), strings.Join(elf2, "\n"), nil
}

func firstDynamicString(file *elf.File, tag elf.DynTag) string {
	values, err := file.DynString(tag)
	if err != nil || len(values) == 0 {
		return ""
	}
	return values[0]
}

func elfSONAME(path string) string {
	// An obsolete object may have been replaced with a pipe or symlink.
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	file, err := elf.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	return firstDynamicString(file, elf.DT_SONAME)
}

func portageELFArch(file *elf.File) (string, string) {
	switch file.Machine {
	case elf.EM_X86_64:
		return "X86_64", "x86_64"
	case elf.EM_386:
		return "X86", "x86"
	case elf.EM_AARCH64:
		return "AARCH64", "arm64"
	case elf.EM_ARM:
		return "ARM", "arm"
	case elf.EM_PPC64:
		return "PPC64", "ppc64"
	case elf.EM_RISCV:
		return "RISCV", "riscv"
	default:
		return file.Machine.String(), strings.ToLower(file.Machine.String())
	}
}

// A missing NEEDED.ELF.2 is normal for a package without ELF objects.
// An unreadable or incomplete record cannot establish that a library is
// unused. Both replacement and registry cleanup need the same decision.
func visitNeeded(path string, visit func([]string)) error {
	data, err := readInstalledFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	lineNo := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		lineNo++
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.Split(line, ";")
		if len(fields) < 5 || fields[1] == "" || strings.ContainsRune(line, '\x00') {
			return fmt.Errorf("merge: malformed %s at line %d", path, lineNo)
		}
		visit(fields)
	}
	return nil
}

func neededProviders(path string) (map[string]string, error) {
	providers := make(map[string]string)
	err := visitNeeded(path, func(fields []string) {
		if fields[2] != "" {
			providers[fields[2]] = filepath.Clean(fields[1])
		}
	})
	return providers, err
}

func installedNeeds(vdbRoot string, excluded ...string) (map[string]bool, error) {
	needed := make(map[string]bool)
	err := walkVDBPackages(vdbRoot, func(pkg string) error {
		for _, exclude := range excluded {
			if pkg == filepath.Clean(exclude) {
				return nil
			}
		}
		return visitNeeded(filepath.Join(pkg, "NEEDED.ELF.2"), func(fields []string) {
			for soname := range strings.SplitSeq(fields[4], ",") {
				if name := strings.TrimSpace(soname); name != "" {
					needed[name] = true
				}
			}
		})
	})
	return needed, err
}

// RecordedLibraryConsumers is a reporting shortcut only. The input maps
// preserved paths to SONAMEs. Packages without NEEDED.ELF.2 are invisible
// here, so never use this result to select rebuilds or remove libraries.
func RecordedLibraryConsumers(root, vdbRoot string, libraries map[string]string) (map[string][]string, error) {
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	wanted := make(map[string]bool)
	for _, name := range libraries {
		if name != "" {
			wanted[name] = true
		}
	}
	users := make(map[string][]string)
	err = walkVDBPackages(vdbRoot, func(pkg string) error {
		cpv := filepath.Base(filepath.Dir(pkg)) + "/" + filepath.Base(pkg)
		return visitNeeded(filepath.Join(pkg, "NEEDED.ELF.2"), func(fields []string) {
			var imports []string
			for raw := range strings.SplitSeq(fields[4], ",") {
				name := strings.TrimSpace(raw)
				if !wanted[name] {
					continue
				}
				// walkVDBPackages visits each package once, in sorted order.
				if recorded := users[name]; len(recorded) > 0 && recorded[len(recorded)-1] == cpv {
					continue
				}
				if imports == nil {
					path := fields[1]
					if !filepath.IsAbs(path) || filepath.Clean(path) != path || libraries[filepath.Join(root, path)] != "" {
						return
					}
					imports = installedImports(tree, strings.TrimPrefix(path, "/"))
					if len(imports) == 0 {
						return
					}
				}
				if slices.Contains(imports, name) {
					users[name] = append(users[name], cpv)
				}
			}
		})
	})
	return users, err
}

// Confirm candidate edges against the installed ELF. A stale row can
// point at a deleted, replaced, or non-regular file in a mounted root.
func installedImports(tree *os.Root, path string) []string {
	f, err := tree.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := elf.NewFile(f)
	if err != nil {
		return nil
	}
	defer file.Close()
	needed, err := file.ImportedLibraries()
	if err != nil {
		return nil
	}
	return needed
}
