package phaseproto

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

const baseWorkerPath = "/usr/sbin:/usr/bin:/sbin:/bin"

// Build tools live on the build host, even when installing into another
// ROOT. Re-read env-update's output so a provider installed earlier in the
// same transaction is visible. Never source shell code or inherit PATH.
func workerPath(request Request) string {
	if request.Environment != "" || (request.Command != "run_phase" && request.Command != "run_phases") {
		return baseWorkerPath
	}
	const profile = "/etc/profile.env"
	info, err := os.Lstat(profile)
	if err != nil || !info.Mode().IsRegular() || !rootControlled(info) || info.Size() > 1<<20 {
		return baseWorkerPath
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		return baseWorkerPath
	}
	return buildPath(string(data), trustedBuildDir)
}

var literalToolDir = regexp.MustCompile("^/[a-zA-Z0-9._+/-]+$")

func buildPath(profile string, trusted func(string) bool) string {
	paths := strings.Split(baseWorkerPath, ":")
	seen := make(map[string]bool)
	for _, path := range paths {
		seen[path] = true
	}
	for line := range strings.SplitSeq(profile, "\n") {
		value, ok := strings.CutPrefix(line, "export ROOTPATH=")
		if !ok {
			continue
		}
		if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
			if len(value) < 2 || value[len(value)-1] != value[0] {
				return baseWorkerPath
			}
			value = value[1 : len(value)-1]
		}
		for path := range strings.SplitSeq(value, ":") {
			if !seen[path] && literalToolDir.MatchString(path) && filepath.Clean(path) == path && trusted(path) {
				seen[path] = true
				paths = append(paths, path)
			}
		}
		break
	}
	return strings.Join(paths, ":")
}

func trustedBuildDir(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	for path != "/" {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || !rootControlled(info) {
			return false
		}
		path = filepath.Dir(path)
	}
	return true
}

func rootControlled(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0 && info.Mode().Perm()&0022 == 0
}

// PMS 11.1 requires POSIX-compatible ASCII classification and ordering.
// If the profile unsets LC_ALL, set the individual categories instead.
// A category explicitly unset by the profile falls back to LANG, then C.
func appendWorkerLocale(env []string, values map[string]string, unset []string) []string {
	individual := slices.Contains(unset, "LC_ALL")
	fallback := slices.Contains(unset, "LC_CTYPE") || slices.Contains(unset, "LC_COLLATE")
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LC_COLLATE", "LANG"} {
		if slices.Contains(unset, key) {
			continue
		}
		value, present := values[key]
		required := key == "LC_ALL" || (individual && (key != "LANG" || fallback))
		if required {
			switch value {
			case "C", "POSIX", "C.UTF-8", "C.utf8":
			default:
				value = "C"
			}
		}
		if present || required {
			env = append(env, key+"="+value)
		}
	}
	return env
}
