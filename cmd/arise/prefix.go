package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

func checkPrefixCommand(cmd string, args []string) error {
	if targetPrefix() == "" {
		return nil
	}
	switch cmd {
	case "installed", "search", "history", "query", "index":
		return nil
	case "info":
		if len(args) > 0 && args[0] == "--value" {
			return nil
		}
	case "doctor":
		if len(args) > 0 && (args[0] == "vdb" || args[0] == "deps" || args[0] == "linkage") {
			return nil
		}
	case "install":
		if (*pretend || *buildPkgOnly) && !*resume && !*autoUnmaskW && !*usePkg && !*usePkgOnly && !*getbinpkg && !*getbinpkgOnly && !*fetchOnly {
			return nil
		}
	}
	return fmt.Errorf("%s: unsupported operation with EPREFIX. Use installed, info --value, doctor vdb, or a source-only --pretend or --buildpkgonly plan", cmd)
}
