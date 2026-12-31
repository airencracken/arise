// Package launchers checks Python entry points and essential build tools.
// It never runs target programs or interprets python-exec policy.
package launchers

import (
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

type Issue struct {
	Package string
	Path    string
	Problem string
	missing bool
}

// Missing distinguishes an absent path from a damaged existing file,
// which the repair commands never replace.
func (i Issue) Missing() bool { return i.missing }

type record struct {
	contents.Entry
	owner     string
	duplicate bool
}

var minor = regexp.MustCompile(`^3\.[0-9]+$`)

func Covers(pkg vdb.Package, path string) bool {
	switch pkg.CP() {
	case "dev-lang/python-exec":
		switch path {
		case "/usr/bin/python", "/usr/bin/python3", "/usr/bin/python-exec2c", "/usr/lib/python-exec/python-exec2":
			return true
		}
	case "dev-lang/python":
		if minor.MatchString(pkg.Slot) {
			base := "/usr/lib/python-exec/python" + pkg.Slot + "/"
			return path == "/usr/bin/python"+pkg.Slot || path == base+"python3" || path == base+"python"
		}
	case "sys-apps/portage":
		v := strings.TrimPrefix(strings.TrimSuffix(path, "/emerge"), "/usr/lib/python-exec/python")
		return path == "/usr/bin/emerge" || minor.MatchString(v) && path == "/usr/lib/python-exec/python"+v+"/emerge"
	}
	return false
}

func inventory(pkgs []vdb.Package) map[string]record {
	entries := map[string]record{}
	for _, pkg := range pkgs {
		switch pkg.CP() {
		case "dev-lang/python", "dev-lang/python-exec", "sys-apps/portage":
		default:
			continue
		}
		for line := range strings.SplitSeq(pkg.Contents, "\n") {
			if !strings.Contains(line, " /usr/bin/") && !strings.Contains(line, " /usr/lib/python-exec/") {
				continue
			}
			e, ok := contents.ParseLine(line)
			if !ok || !Covers(pkg, e.Path) {
				continue
			}
			_, duplicate := entries[e.Path]
			entries[e.Path] = record{e, pkg.CPV(), duplicate}
		}
	}
	return entries
}

func Inspect(tree *os.Root, pkgs []vdb.Package) []Issue {
	return inspect(tree, inventory(pkgs))
}

func inspect(tree *os.Root, entries map[string]record) []Issue {
	var issues []Issue
	for path, r := range entries {
		problem, missing := check(tree, r, entries)
		if problem != "" {
			issues = append(issues, Issue{r.owner, path, problem, missing})
		}
	}
	slices.SortFunc(issues, func(a, b Issue) int { return strings.Compare(a.Path, b.Path) })
	return issues
}

func check(tree *os.Root, r record, entries map[string]record) (string, bool) {
	if r.duplicate {
		return "Multiple launcher records for " + r.Path, false
	}
	name := strings.TrimPrefix(r.Path, "/")
	info, err := tree.Lstat(name)
	if os.IsNotExist(err) {
		return "Missing or unusable " + r.Path, true
	}
	if err != nil {
		return err.Error(), false
	}
	if r.Type == "sym" {
		target, err := tree.Readlink(name)
		if err != nil || target != r.LinkTarget {
			return "Unexpected launcher link at " + r.Path, false
		}
		// A sound link to a missing dispatcher is not a broken Portage file.
		// The next recorded object is checked under its own package.
		if targetPath, ok := linkDestination(r); ok && entries[targetPath].owner != "" {
			return "", false
		}
		info, err = tree.Stat(name)
		if err == nil && executable(info) {
			return "", false
		}
		return "Missing or unusable " + r.Path, false
	}
	if r.Type != "obj" || !executable(info) {
		return "Missing or unusable " + r.Path, false
	}
	if contents.ValidDigest(r.MD5) {
		if _, err := readProgram(tree, r); err != nil {
			return err.Error(), false
		}
	}
	return "", false
}

func executable(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() > 0 && info.Mode().Perm()&0111 != 0
}

func linkDestination(r record) (string, bool) {
	if r.Type != "sym" || filepath.IsAbs(r.LinkTarget) {
		return "", false
	}
	path := filepath.Join(filepath.Dir(r.Path), r.LinkTarget)
	if name := filepath.Base(r.Path); toolAliases[name] != "" && r.LinkTarget == toolAliases[name] {
		return path, true
	}
	switch r.Path {
	case "/usr/bin/python", "/usr/bin/python3":
		return path, r.LinkTarget == "python-exec2c"
	case "/usr/bin/emerge":
		return path, r.LinkTarget == "../lib/python-exec/python-exec2"
	}
	v := strings.TrimPrefix(filepath.Base(filepath.Dir(r.Path)), "python")
	if !minor.MatchString(v) {
		return "", false
	}
	switch filepath.Base(r.Path) {
	case "python":
		return path, r.LinkTarget == "python3"
	case "python3":
		return path, r.LinkTarget == "../../../bin/python"+v
	}
	return "", false
}

const maxFile = 32 << 20

// CONTENTS uses MD5. This checks correspondence with the installed file.
// Trust in the backup must come from the administrator.
func readProgram(tree *os.Root, r record) ([]byte, error) {
	name := strings.TrimPrefix(r.Path, "/")
	original, err := tree.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !executable(original) || original.Size() > maxFile {
		return nil, fmt.Errorf("expected a regular executable of at most 32 MiB at %s", r.Path)
	}
	f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(original, fi) || !executable(fi) || fi.Size() > maxFile {
		return nil, fmt.Errorf("invalid executable or size for %s", r.Path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFile || !strings.EqualFold(fmt.Sprintf("%x", md5.Sum(data)), r.MD5) {
		return nil, fmt.Errorf("installed CONTENTS checksum mismatch for %s", r.Path)
	}
	return data, nil
}
