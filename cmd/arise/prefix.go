package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/eprefix"
	"github.com/airencracken/arise/internal/phaseproto"
)

// Prefix builds can set this with -ldflags "-X main.builtInPrefix=/path".
// An explicit EPREFIX, including the empty string, selects the target instead.
var builtInPrefix string

func targetPrefix() string {
	prefix, _ := phaseproto.NormalizePrefix(commandEnv("EPREFIX", builtInPrefix))
	return prefix // the dispatcher checks invalid values before using any path
}

// VDB, world, caches and configuration live under EROOT. Paths from VDB
// CONTENTS already include EPREFIX, so file checks still use commandRootPath.
func commandStatePath(path string) string {
	return commandRootPath(filepath.Join(targetPrefix(), path))
}

func prefixDefault(path string) string {
	if targetPrefix() == "" {
		return path
	}
	return commandStatePath(path)
}

func validatePrefixTarget() error {
	prefix, err := phaseproto.NormalizePrefix(commandEnv("EPREFIX", builtInPrefix))
	if err != nil || prefix == "" {
		return err
	}
	root := commandEnv("ROOT", "/")
	if !filepath.IsAbs(root) {
		return fmt.Errorf("Prefix requires absolute ROOT, got %q", root)
	}
	if filepath.Clean(root) == "/" {
		return nil
	}
	// Do not follow an absolute symlink from a mounted target into the host.
	for _, name := range strings.Split(prefix[1:], "/") {
		root = filepath.Join(root, name)
		info, err := os.Lstat(root)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("EPREFIX component %q must be a directory in the mounted root", root)
		}
	}
	return nil
}

// An explicit backup can live elsewhere. For an in-tree database verify
// its location before any reader follows intermediate links on the host.
// doctor rescue does this itself to preserve independent queue findings.
func checkMountedReadDatabase(cmd string, args []string) error {
	switch cmd {
	case "doctor":
		if len(args) == 0 {
			return nil
		}
		switch args[0] {
		case "vdb", "linkage", "deps", "llvm":
		default:
			return nil
		}
	case "installed", "sets", "slots":
	default:
		return nil
	}
	root := commandStatePath("/")
	if root == "/" {
		return nil
	}
	if !filepath.IsAbs(root) {
		return fmt.Errorf("inspect an installation with an absolute ROOT, got %q", root)
	}
	rel, err := filepath.Rel(root, *vdbDir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("cannot open target %q. Check ROOT, EPREFIX, and the mount: %w", root, err)
	}
	defer tree.Close()
	if issue := rescueDatabaseIssue(tree, root, *vdbDir); issue != "" {
		return fmt.Errorf("cannot read %q. %s", *vdbDir, issue)
	}
	return nil
}

func checkPrefixCommand(cmd string, args []string) error {
	if err := checkMountedReadDatabase(cmd, args); err != nil {
		return err
	}
	if targetPrefix() == "" {
		return nil
	}
	switch cmd {
	case "rescue":
		if len(args) > 0 && (args[0] == "plan" || args[0] == "apply") && commandRootPath("/") != "/" {
			return nil
		}
	case "uninstall", "unmerge", "remove":
		if filepath.Clean(commandEnv("ROOT", "/")) != "/" {
			if err := checkMountedPrefixState(); err != nil {
				return err
			}
			for _, path := range []string{*journalDir, filepath.Join(*binpkgDir, ".arise-recovery")} {
				rel, err := filepath.Rel(commandStatePath("/"), path)
				if err != nil || !filepath.IsLocal(rel) {
					return fmt.Errorf("uninstall: journal and recovery paths must be inside EPREFIX")
				}
				if err := eprefix.CheckDirectories(commandStatePath("/"), rel); err != nil {
					return err
				}
			}
			return nil
		}
	case "config":
		if commandEnv("ROOT", "/") == "/" && *vdbDir == commandStatePath("/var/db/pkg") && *portageConfigRoot == commandStatePath("/etc/portage") {
			return nil
		}
		return fmt.Errorf("config: EPREFIX requires ROOT=/ and the Prefix's own VDB and configuration")
	case "clean":
		if filepath.Clean(commandEnv("ROOT", "/")) == "/" || len(args) > 0 && args[0] == "cache" {
			return nil
		}
		return fmt.Errorf("clean: mounted Prefix cleanup is unsupported")
	case "bugs", "commands", "libraries", "use", "alternatives", "sets", "slots", "overlays", "installed", "search", "history", "query", "index":
		return nil
	case "info":
		if len(args) > 0 && (args[0] == "--value" || args[0] == "--is-protected" || args[0] == "--filter-protected") {
			return nil
		}
	case "doctor":
		if len(args) > 0 {
			switch args[0] {
			case "vdb", "deps", "linkage", "rescue", "portage", "llvm":
				return nil
			}
		}
	case "install":
		if *resume || *autoUnmaskW || *getbinpkg || *getbinpkgOnly || *fetchOnly {
			break
		}
		if (*pretend || *buildPkgOnly) && !*usePkg && !*usePkgOnly {
			return nil
		}
		if *usePkgOnly && !*buildPkgOnly && filepath.Clean(commandEnv("ROOT", "/")) != "/" {
			return checkMountedPrefixState()
		}
	}
	return fmt.Errorf("%s: unsupported operation with EPREFIX. Use installed, info --value, doctor vdb, source-only --pretend or --buildpkgonly, or --usepkgonly or uninstall with a mounted ROOT", cmd)
}

func checkMountedPrefixState() error {
	root := commandEnv("ROOT", "/")
	if err := eprefix.CheckDatabase(root, targetPrefix(), *vdbDir); err != nil {
		return err
	}
	if *worldFile != commandStatePath("/var/lib/portage/world") || *portageConfigRoot != commandStatePath("/etc/portage") {
		return fmt.Errorf("EPREFIX requires the mounted Prefix's own configuration and world file")
	}
	return eprefix.CheckDirectories(commandStatePath("/"), "etc/portage", "var/lib/portage", "var/log", "var/tmp/arise", "var/lib/arise")
}

// pkg_config executes code from the installed record on the running system.
// Reject redirected records and packages installed for a different Prefix.
func validatePrefixConfigRecord(prefix, record string) error {
	for _, path := range []string{record, filepath.Join(prefix, "etc/portage")} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if resolved != path {
			return fmt.Errorf("EPREFIX requires an unredirected path, %q resolves to %q", path, resolved)
		}
	}
	for _, name := range []string{"EPREFIX", "environment.bz2", filepath.Base(record) + ".ebuild"} {
		info, err := os.Lstat(filepath.Join(record, name))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected a regular %s in %q", name, record)
		}
	}
	data, err := os.ReadFile(filepath.Join(record, "EPREFIX"))
	if err != nil {
		return err
	}
	if strings.TrimSuffix(string(data), "\n") != prefix {
		return fmt.Errorf("installed EPREFIX in %q does not match %q", record, prefix)
	}
	return nil
}
