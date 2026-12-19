// Package restartneeded detects processes whose executable was replaced during
// a package transaction. Such processes keep running the unlinked image and
// may fail in surprising ways until their service is reloaded or restarted.
package restartneeded

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const deletedSuffix = " (deleted)"

// Process is the stable portion of a /proc process record needed for a
// before/after comparison.
type Process struct {
	PID        int
	StartTime  string
	Executable string
	Name       string
}

// Snapshot records processes visible below procRoot. Permission failures and
// processes which disappear during the scan are intentionally skipped.
func Snapshot(procRoot string) map[int]Process {
	result := make(map[int]Process)
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return result
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || !entry.IsDir() {
			continue
		}
		base := filepath.Join(procRoot, entry.Name())
		executable, err := os.Readlink(filepath.Join(base, "exe"))
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(base, "stat"))
		if err != nil {
			continue
		}
		startTime, ok := parseStartTime(string(stat))
		if !ok {
			continue
		}
		name := processName(base, executable)
		result[pid] = Process{PID: pid, StartTime: startTime, Executable: executable, Name: name}
	}
	return result
}

// NewlyDeleted returns processes that survived the transaction with the same
// identity but changed from a linked executable to an unlinked one.
func NewlyDeleted(before, after map[int]Process) []Process {
	var result []Process
	for pid, current := range after {
		if pid == os.Getpid() {
			continue
		}
		previous, existed := before[pid]
		if !existed || previous.StartTime != current.StartTime {
			continue
		}
		if strings.HasSuffix(previous.Executable, deletedSuffix) || !strings.HasSuffix(current.Executable, deletedSuffix) {
			continue
		}
		if strings.TrimSuffix(current.Executable, deletedSuffix) != previous.Executable {
			continue
		}
		result = append(result, current)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].PID < result[j].PID })
	return result
}

// Warning formats operator guidance without attempting a potentially unsafe
// automatic restart of a remote-access or other critical service.
func Warning(processes []Process, verbose bool) string {
	if len(processes) == 0 {
		return ""
	}
	var output strings.Builder
	severity, noun := "warning", "processes are"
	if len(processes) == 1 {
		noun = "process is"
	}
	groups := make(map[string][]Process)
	var paths []string
	for _, process := range processes {
		path := strings.TrimSuffix(process.Executable, deletedSuffix)
		if process.Name == "sshd" || filepath.Base(path) == "sshd" {
			severity = "critical"
		}
		if len(groups[path]) == 0 {
			paths = append(paths, path)
		}
		groups[path] = append(groups[path], process)
	}
	sort.Slice(paths, func(i, j int) bool {
		if len(groups[paths[i]]) != len(groups[paths[j]]) {
			return len(groups[paths[i]]) > len(groups[paths[j]])
		}
		return paths[i] < paths[j]
	})
	fmt.Fprintf(&output, "arise: %s: %d %s still running older executables.\n", severity, len(processes), noun)
	for _, path := range paths {
		group := groups[path]
		if len(group) == 1 {
			fmt.Fprintf(&output, "  %s  pid %d (%s)\n", printable(path), group[0].PID, printable(group[0].Name))
			continue
		}
		fmt.Fprintf(&output, "  %s  %d processes\n", printable(path), len(group))
		if verbose {
			for _, process := range group {
				fmt.Fprintf(&output, "    pid %d (%s)\n", process.PID, printable(process.Name))
			}
		}
	}
	output.WriteString("Restart affected services or relaunch applications when safe.\n")
	if severity == "critical" {
		output.WriteString("For sshd, validate the new binary with `sshd -t`, keep this session open, then reload the existing listener (for example `kill -HUP <pid>`) and test a second connection.\n")
	}
	return output.String()
}

// Both comm and the executable path can contain terminal control bytes.
func printable(s string) string {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return strconv.Quote(s)
		}
	}
	return s
}

func parseStartTime(stat string) (string, bool) {
	// The comm field is parenthesized and may itself contain spaces or ')'. The
	// remaining fields begin after the last ") "; starttime is field 22, or
	// index 19 in the remainder beginning with field 3 (state).
	end := strings.LastIndex(stat, ") ")
	if end < 0 {
		return "", false
	}
	fields := strings.Fields(stat[end+2:])
	if len(fields) <= 19 {
		return "", false
	}
	return fields[19], true
}

func processName(base, executable string) string {
	if content, err := os.ReadFile(filepath.Join(base, "comm")); err == nil {
		if name := strings.TrimSpace(string(content)); name != "" {
			return name
		}
	}
	return filepath.Base(strings.TrimSuffix(executable, deletedSuffix))
}
