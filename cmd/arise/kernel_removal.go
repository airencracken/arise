package main

import (
	"bytes"
	"compress/bzip2"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

// Keep the installed lifecycle responsible for running the hook. Check
// both the stored ebuild and the implementation in the saved environment.
func knownGentooRemoval(dir, stored, phase string) bool {
	if phase != "pkg_postrm" || removalHookCount(stored, phase) != 1 {
		return false
	}
	a, err := atom.Parse(filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir))
	if err != nil || a.Version == nil || (a.CP() != "sys-kernel/gentoo-sources" && a.CP() != "dev-lang/rust-bin") {
		return false
	}
	repo, err := os.ReadFile(filepath.Join(dir, "repository"))
	if err != nil || strings.TrimSpace(string(repo)) != "gentoo" {
		return false
	}
	env, framed, ok := removalSnapshot(dir)
	if !ok {
		return false
	}
	if a.CP() == "dev-lang/rust-bin" {
		return framed && rustCleanupOnly(stored, env)
	}
	if !kernelWarningWrapper(stored) {
		return false
	}
	if strings.Contains(env, "pkg_postrm") {
		return strings.Count(env, "pkg_postrm") == 3 && strings.Contains(env, "\npkg_postrm () \n{ \n    kernel-2_pkg_postrm\n}\n") && warningOnlyKernelHook(env)
	}
	return !framed && legacyKernelWarning()
}

func rustCleanupOnly(stored, env string) bool {
	return strings.Contains(stored, "\nEAPI=8\n") &&
		strings.HasSuffix(strings.TrimSpace(stored), "\npkg_postrm() {\n\teselect rust cleanup\n}") &&
		strings.Count(env, "pkg_postrm") == 1 &&
		strings.Contains(env, "\npkg_postrm () \n{ \n    eselect rust cleanup\n}\n") &&
		!strings.Contains(env, "\neselect ()") && !strings.Contains(env, "\nfunction eselect")
}

func kernelWarningWrapper(stored string) bool {
	return (strings.Contains(stored, "\nEAPI=\"8\"\nETYPE=\"sources\"\n") ||
		strings.Contains(stored, "\nEAPI=\"8\"\n\nETYPE=\"sources\"\n")) &&
		(strings.Contains(stored, "\ninherit kernel-2\n") || strings.Contains(stored, "\ninherit check-reqs kernel-2\n")) &&
		strings.HasSuffix(strings.TrimSpace(stored), "\npkg_postrm() {\n\tkernel-2_pkg_postrm\n}") &&
		strings.Count(stored, "kernel-2_pkg_postrm") == 1
}

// Phase names in V3 headers and DEFINED_PHASES are metadata, not extra
// function definitions. Only discount complete, literal declaration lines.
var removalMetadata = regexp.MustCompile(`(?m)^(# ARISE_LIFECYCLE_PHASES [a-z_ ]+|declare -- DEFINED_PHASES="[a-z_ ]+")$`)

func removalSnapshot(dir string) (string, bool, bool) {
	f, err := os.Open(filepath.Join(dir, "environment.bz2"))
	if err != nil {
		return "", false, false
	}
	defer f.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(bzip2.NewReader(f), limit+1))
	if err != nil || len(data) > limit || bytes.Contains(data, []byte("pkg_prerm")) {
		return "", false, false
	}
	_, phases, err := phaseproto.ParseSavedEnvironmentHeader(data)
	if err != nil || (phases != nil && !phases["pkg_postrm"]) {
		return "", false, false
	}
	if phases != nil {
		return removalMetadata.ReplaceAllString(string(data), ""), true, true
	}
	return string(data), false, true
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
