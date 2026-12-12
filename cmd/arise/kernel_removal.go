package main

import (
	"compress/bzip2"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
)

// The Gentoo sources hook delegates to an informational warning about
// locally modified files. Certify both the wrapper and the implementation.
// Run it through the normal installed lifecycle, including for old Arise
// variable-only snapshots which must source the eclass again.
func kernelRemovalWarning(dir, stored, phase string) bool {
	if phase != "pkg_postrm" || !kernelWarningWrapper(stored) {
		return false
	}
	a, err := atom.Parse(filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir))
	if err != nil || a.Version == nil || a.CP() != "sys-kernel/gentoo-sources" {
		return false
	}
	repo, err := os.ReadFile(filepath.Join(dir, "repository"))
	if err != nil || strings.TrimSpace(string(repo)) != "gentoo" {
		return false
	}
	return installedKernelWarning(dir)
}

func kernelWarningWrapper(stored string) bool {
	return removalHookCount(stored, "pkg_postrm") == 1 &&
		strings.Contains(stored, "\nEAPI=\"8\"\nETYPE=\"sources\"\n") &&
		strings.Contains(stored, "\ninherit kernel-2\n") &&
		strings.HasSuffix(strings.TrimSpace(stored), "\npkg_postrm() {\n\tkernel-2_pkg_postrm\n}") &&
		strings.Count(stored, "kernel-2_pkg_postrm") == 1
}

func installedKernelWarning(dir string) bool {
	f, err := os.Open(filepath.Join(dir, "environment.bz2"))
	if err != nil {
		return false
	}
	defer f.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(bzip2.NewReader(f), limit+1))
	if err != nil || len(data) > limit {
		return false
	}
	env := string(data)
	if strings.Contains(env, "pkg_prerm") {
		return false
	}
	if strings.Contains(env, "pkg_postrm") {
		return strings.Count(env, "pkg_postrm") == 3 && strings.Contains(env, "\npkg_postrm () \n{ \n    kernel-2_pkg_postrm\n}") && warningOnlyKernelHook(env)
	}
	return legacyKernelWarning()
}

func legacyKernelWarning() bool {
	repos, err := portage.EffectiveRepositoryPolicyOrder(*portageConfigRoot)
	if err != nil {
		return false
	}
	for _, repo := range repos {
		path := filepath.Join(repo.Location, "eclass", "kernel-2.eclass")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		if filepath.Clean(repo.Location) != filepath.Clean(*repoPath) {
			return false
		}
	}
	src, err := os.ReadFile(filepath.Join(*repoPath, "eclass", "kernel-2.eclass"))
	return err == nil && strings.Count(strings.ReplaceAll(string(src), "# @FUNCTION: kernel-2_pkg_postrm", ""), "kernel-2_pkg_postrm") == 1 && warningOnlyKernelHook(string(src))
}

var kernelWarningLine = regexp.MustCompile(`^ewarn "[a-zA-Z0-9 /.:,-]+"$`)

func warningOnlyKernelHook(src string) bool {
	_, body, ok := strings.Cut(src, "\nkernel-2_pkg_postrm() {\n")
	if !ok {
		_, body, ok = strings.Cut(src, "\nkernel-2_pkg_postrm () \n{ \n")
	}
	if !ok {
		return false
	}
	guards := []string{`[[ ${ETYPE} == headers ]] && return 0`, `[[ -e ${EROOT}/usr/src/linux-${KV_FULL} ]] || return 0`}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "}" {
			return len(guards) == 0
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSuffix(line, ";")
		if len(guards) > 0 {
			if line != guards[0] {
				return false
			}
			guards = guards[1:]
		} else if !kernelWarningLine.MatchString(line) && line != `ewarn "${EROOT}/usr/src/linux-${KV_FULL}"` {
			return false
		}
	}
	return false
}
