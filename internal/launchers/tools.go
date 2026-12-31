package launchers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

// Limit recovery to ordinary public executables and their known relative
// aliases. Never derive a destination from a donor inventory or user path.
var toolOwners = map[string]string{
	"bash": "app-shells/bash", "gmake": "dev-build/make",
	"gtar": "app-arch/tar", "gzip-reference": "app-arch/gzip",
	"bzip2-reference": "app-arch/bzip2", "xz": "app-arch/xz-utils", "zstd": "app-arch/zstd",
	"gpatch": "sys-devel/patch", "gsed": "sys-apps/sed", "grep": "sys-apps/grep",
	"gawk": "sys-apps/gawk", "gfind": "sys-apps/findutils", "gxargs": "sys-apps/findutils",
	"env": "sys-apps/coreutils", "cat": "sys-apps/coreutils", "cp": "sys-apps/coreutils",
	"mkdir": "sys-apps/coreutils", "rm": "sys-apps/coreutils", "mv": "sys-apps/coreutils",
	"install": "sys-apps/coreutils", "chmod": "sys-apps/coreutils", "ln": "sys-apps/coreutils",
}
var toolAliases = map[string]string{
	"sh": "bash", "make": "gmake", "tar": "gtar", "gzip": "gzip-reference",
	"bzip2": "bzip2-reference", "patch": "gpatch", "sed": "gsed", "awk": "gawk",
	"find": "gfind", "xargs": "gxargs",
}

func toolMatches(cp string, e contents.Entry) bool {
	name := filepath.Base(e.Path)
	if impl, ok := toolAliases[name]; ok {
		if e.Type == "sym" {
			return e.LinkTarget == impl && (cp == toolOwners[impl] || cp == "app-alternatives/"+name)
		}
		// Older systems installed the program directly.
		return name != "sh" && cp == toolOwners[impl] && e.Type == "obj"
	}
	return cp == toolOwners[name] && e.Type == "obj"
}

var errNoTools = errors.New("no supported build tools in the installed database")

func toolInventory(mergedUsr bool, pkgs []vdb.Package, names []string) (map[string]record, error) {
	wanted := map[string]bool{}
	for _, name := range names {
		if toolOwners[name] == "" && toolAliases[name] == "" {
			return nil, fmt.Errorf("unsupported rescue tool %q", name)
		}
		wanted[name] = true
	}
	all := map[string]record{}
	seen := map[string]bool{}
	found := map[string]bool{}
	for _, pkg := range pkgs {
		for line := range strings.SplitSeq(pkg.Contents, "\n") {
			if !strings.Contains(line, "/bin/") {
				continue
			}
			e, ok := contents.ParseLine(line)
			if !ok {
				continue
			}
			name := filepath.Base(e.Path)
			if e.Path != "/bin/"+name && e.Path != "/usr/bin/"+name || toolOwners[name] == "" && toolAliases[name] == "" {
				continue
			}
			// Merged-usr installations can record both /bin and /usr/bin.
			// Approve and stage only the physical path, and detect aliases
			// of the same file before checking ownership.
			if mergedUsr && strings.HasPrefix(e.Path, "/bin/") {
				e.Path = "/usr" + e.Path
			}
			if seen[e.Path] {
				return nil, fmt.Errorf("ambiguous tool ownership at %s", e.Path)
			}
			seen[e.Path] = true
			if !toolMatches(pkg.CP(), e) {
				continue
			}
			all[e.Path] = record{Entry: e, owner: pkg.CPV()}
			found[name] = true
		}
	}
	for _, name := range names {
		if !found[name] {
			return nil, fmt.Errorf("no supported installed record for %s", name)
		}
	}
	selected := map[string]record{}
	for path, r := range all {
		if len(wanted) > 0 && !wanted[filepath.Base(path)] {
			continue
		}
		selected[path] = r
		if r.Type == "sym" {
			dest := filepath.Join(filepath.Dir(path), r.LinkTarget)
			target, ok := all[dest]
			if !ok || target.Type != "obj" {
				return nil, fmt.Errorf("missing installed tool record for %s", dest)
			}
			selected[dest] = target
		}
	}
	if len(selected) == 0 {
		return nil, errNoTools
	}
	for _, r := range selected {
		if r.Type == "obj" && !contents.ValidDigest(r.MD5) {
			return nil, fmt.Errorf("invalid installed checksum for %s", r.Path)
		}
	}
	return selected, nil
}

// Tools checks a mounted installation against its own CONTENTS. With a
// reviewed digest the caller must hold the VDB lock for the entire call.
func Tools(ctx context.Context, tree *os.Root, source string, pkgs []vdb.Package, names []string, approved string) (Plan, error) {
	bin, linkErr := tree.Readlink("bin")
	entries, err := toolInventory(linkErr == nil && bin == "usr/bin", pkgs, names)
	if err != nil {
		return Plan{}, err
	}
	p, err := buildPlan(tree, source, "rescue-tools", entries)
	if err != nil || approved == "" {
		return p, err
	}
	return restorePlan(ctx, tree, p, entries, approved)
}

// Prefix combines the two inventories before approving any action. Paths
// have already been checked against EPREFIX and rebased to the opened tree.
func Prefix(ctx context.Context, tree *os.Root, source string, pkgs []vdb.Package, approved string) (Plan, error) {
	entries, err := prefixInventory(tree, pkgs)
	if err != nil {
		return Plan{}, err
	}
	if len(entries) == 0 {
		return Plan{}, errNoTools
	}
	p, err := buildPlan(tree, source, "rescue-prefix", entries)
	if err != nil || approved == "" {
		return p, err
	}
	return restorePlan(ctx, tree, p, entries, approved)
}

func checkOwners(tree *os.Root, pkgs []vdb.Package, entries map[string]record) error {
	bin, err := tree.Readlink("bin")
	merged := err == nil && bin == "usr/bin"
	// Even an unrelated package claiming a launcher makes ownership ambiguous.
	for _, pkg := range pkgs {
		for line := range strings.SplitSeq(pkg.Contents, "\n") {
			if !strings.Contains(line, "/bin/") && !strings.Contains(line, "/lib/python-exec/") {
				continue
			}
			e, ok := contents.ParseLine(line)
			if !ok {
				continue
			}
			name := e.Path
			if merged && strings.HasPrefix(name, "/bin/") {
				name = "/usr" + name
			}
			if r, exists := entries[name]; exists && r.owner != pkg.CPV() {
				return fmt.Errorf("ambiguous ownership of %s", name)
			}
		}
	}
	return nil
}

// InspectPrefix checks the same programs and aliases as Prefix, without
// opening a donor. Missing support records are normal on minimal systems.
func InspectPrefix(tree *os.Root, pkgs []vdb.Package) ([]Issue, error) {
	entries, err := prefixInventory(tree, pkgs)
	return inspect(tree, entries), err
}

func prefixInventory(tree *os.Root, pkgs []vdb.Package) (map[string]record, error) {
	entries := inventory(pkgs)
	bin, err := tree.Readlink("bin")
	merged := err == nil && bin == "usr/bin"
	tools, err := toolInventory(merged, pkgs, nil)
	if err != nil && !errors.Is(err, errNoTools) {
		return entries, err
	}
	for name, r := range tools {
		entries[name] = r
	}
	if err := checkOwners(tree, pkgs, entries); err != nil {
		return entries, err
	}
	return entries, nil
}
