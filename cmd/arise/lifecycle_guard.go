package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var removalHookName = regexp.MustCompile(`\bpkg_(prerm|postrm)\b`)
var liveRootEmptyGuard = regexp.MustCompile(`^if \[\[ -z \$\{ROOT\}( && -[efd] \$\{EPREFIX\}/[A-Za-z0-9_./+-]+)? \]\] ?; then$`)
var guardedSimpleCommand = regexp.MustCompile(`^[A-Za-z0-9_./+-]+(?:[ \t]+[A-Za-z0-9_./+-]+)*$`)

// Only a small, structural subset is certified as unreachable on ROOT=/.
// Reject unfamiliar shell syntax rather than trying to interpret Bash here.
func lifecycleNoopWithLiveRoot(ebuild, phase string) bool {
	if removalHookCount(ebuild, phase) != 1 {
		return false
	}
	lines := strings.Split(ebuild, "\n")
	start := -1
	for index, line := range lines {
		if strings.TrimSpace(line) == phase+"() {" {
			if start != -1 {
				return false
			}
			start = index + 1
		}
	}
	if start < 0 {
		return false
	}
	guarded, guards := false, 0
	for _, line := range lines[start:] {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		switch line {
		case "}":
			return guards > 0 && !guarded
		case "fi":
			if !guarded {
				return false
			}
			guarded = false
		default:
			if liveRootEmptyGuard.MatchString(line) {
				if guarded {
					return false
				}
				guarded = true
				guards++
				continue
			}
			if !guarded || !guardedSimpleCommand.MatchString(line) {
				return false
			}
			switch strings.Fields(line)[0] {
			case "if", "then", "else", "elif", "fi", "case", "esac", "for", "while", "until", "do", "done", "function":
				return false
			}
		}
	}
	return false
}

func removalHookDeclared(ebuild, phase string) bool { return removalHookCount(ebuild, phase) != 0 }

func removalHookCount(ebuild, phase string) int {
	count := 0
	for _, line := range strings.Split(ebuild, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		for _, name := range removalHookName.FindAllString(line, -1) {
			if name == phase {
				count++
			}
		}
	}
	return count
}

// ABI 4 saved exports without functions. Accept only the literal empty
// postrm override used by e.g. Subversion. The installed lifecycle still
// runs it. Never treat a newer or function-bearing snapshot as exports.
func legacyEmptyPostrm(dir, source, phase string) bool {
	if phase != "pkg_postrm" || removalHookCount(source, phase) != 1 ||
		!strings.Contains(source, "\npkg_postrm() {\n\t:\n}\n") || removalHookDeclared(source, "pkg_prerm") {
		return false
	}
	abi, err := os.ReadFile(filepath.Join(dir, "ARISE_PHASE_ENV_ABI"))
	if err != nil || strings.TrimSpace(string(abi)) != "4" {
		return false
	}
	api, err := os.ReadFile(filepath.Join(dir, "EAPI"))
	if err != nil || strings.TrimSpace(string(api)) != "8" {
		return false
	}
	declared, err := os.ReadFile(filepath.Join(dir, "DEFINED_PHASES"))
	if err != nil {
		return false
	}
	count := 0
	for _, name := range strings.Fields(string(declared)) {
		switch strings.TrimPrefix(name, "pkg_") {
		case "postrm":
			count++
		case "prerm":
			return false
		}
	}
	if count != 1 {
		return false
	}
	data, framed, ok := removalSnapshot(dir)
	if !ok || framed {
		return false
	}
	vars := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(data, "\n"), "\n") {
		m := legacyExport.FindStringSubmatch(line)
		if m == nil {
			return false
		}
		if _, duplicate := vars[m[1]]; duplicate {
			return false
		}
		vars[m[1]] = m[2]
	}
	return vars["CATEGORY"] == filepath.Base(filepath.Dir(dir)) && vars["PF"] == filepath.Base(dir) && vars["EAPI"] == "8"
}

var legacyExport = regexp.MustCompile(`^export ([a-zA-Z_][a-zA-Z0-9_]*)='([^'\x00]*)'$`)
