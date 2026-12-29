package world

import (
	"errors"
	"os"
	"strings"

	"github.com/airencracken/arise/internal/journal"
)

// ChangeSelectionsLocked journals the final world write for cleanup and
// undo. Callers hold the VDB and world locks through all package commits.
func ChangeSelectionsLocked(root, dir, path string, entries []string, restore bool) error {
	var j *journal.Journal
	var err error
	if root == "/" {
		j, err = journal.BeginLiveRoot(dir)
	} else {
		j, err = journal.Begin(dir, root)
	}
	if err != nil {
		return err
	}
	if err = j.Capture(path); err == nil {
		if restore {
			err = reselectLocked(path, entries)
		} else {
			err = DeselectLocked(path, entries)
		}
	}
	if err == nil {
		err = j.Commit()
	}
	if err != nil {
		return errors.Join(err, j.Rollback())
	}
	return nil
}

// Preserve comments, order, and selections added after the cleanup.
func reselectLocked(path string, entries []string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for line := range strings.SplitSeq(string(raw), "\n") {
		have[strings.TrimSpace(line)] = true
	}
	var add strings.Builder
	for _, entry := range entries {
		if !have[entry] {
			have[entry] = true
			add.WriteString(entry)
			add.WriteByte('\n')
		}
	}
	if add.Len() == 0 {
		return nil
	}
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		raw = append(raw, '\n')
	}
	return saveText(path, string(raw)+add.String())
}
