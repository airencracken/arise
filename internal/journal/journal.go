// Package journal provides a durable, path-confined filesystem undo journal.
package journal

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const Version = 6

const entriesLogName = "entries.jsonl"

type Xattr struct {
	Name  string `json:"name"`
	Value []byte `json:"value"`
}

type Entry struct {
	Path   string      `json:"path"`
	Kind   string      `json:"kind"` // absent, file, directory, symlink
	Mode   os.FileMode `json:"mode,omitempty"`
	Link   string      `json:"link,omitempty"`
	Backup string      `json:"backup,omitempty"`
	UID    uint32      `json:"uid,omitempty"`
	GID    uint32      `json:"gid,omitempty"`
	Dev    uint64      `json:"dev,omitempty"`
	Ino    uint64      `json:"ino,omitempty"`
	Nlink  uint64      `json:"nlink,omitempty"`
	// Versions 1–5 encoded nanoseconds in one int64. Version 6 stores
	// seconds and nanoseconds separately, including the Unix epoch.
	Times          []unix.Timespec `json:"times,omitempty"`
	ATime          int64           `json:"atime_ns,omitempty"`
	MTime          int64           `json:"mtime_ns,omitempty"`
	Xattrs         []Xattr         `json:"xattrs,omitempty"`
	XattrsComplete bool            `json:"xattrs_complete,omitempty"`
}

type State struct {
	// Package commits keep the capture log until finalization succeeds.
	Package  bool    `json:"package_commit,omitempty"`
	Version  int     `json:"version"`
	Status   string  `json:"status"`
	Root     string  `json:"root"`
	LiveRoot bool    `json:"live_root,omitempty"`
	Entries  []Entry `json:"entries"`
}

type Journal struct {
	mu       sync.Mutex
	dir      string
	state    State
	captured map[string]bool
	io       journalIO
	// Entries present in state.json before reading the append-only log.
	inlineEntries int
	needsActive   bool
	committedFile os.FileInfo
}

type journalFile interface {
	io.Writer
	Sync() error
	Close() error
}

type journalIO struct {
	openFile      func(string, int, os.FileMode) (journalFile, error)
	rename        func(string, string) error
	syncDirectory func(string) error
}

var systemJournalIO = journalIO{
	openFile: func(path string, flag int, mode os.FileMode) (journalFile, error) {
		return os.OpenFile(path, flag, mode)
	},
	rename:        os.Rename,
	syncDirectory: syncDirectory,
}

type Summary struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Root    string `json:"root"`
	Entries int    `json:"entries"`
}

// List returns deterministic journal metadata without modifying recovery
// state. Invalid journal directories fail visibly instead of being skipped.
func List(base string) ([]Summary, error) {
	summaries := []Summary{}
	err := Visit(base, func(j *Journal) { summaries = append(summaries, j.Summary()) })
	if err != nil {
		return nil, err
	}
	return summaries, nil
}

// Visit opens one operation at a time in journal ID order. Callers must
// discard partial results if a later operation cannot be read.
func Visit(base string, visit func(*Journal)) error {
	entries, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("journal: list operations: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		operation, err := Open(filepath.Join(base, entry.Name()))
		if err != nil {
			return err
		}
		visit(operation)
	}
	return nil
}

// Paths yields captured paths relative to the journal root, in capture order.
func (j *Journal) Paths(yield func(string) bool) {
	for _, entry := range j.state.Entries {
		if !yield(entry.Path) {
			return
		}
	}
}

// Updated is the last observed journal file modification, not a transaction timestamp.
func (j *Journal) Updated() time.Time {
	var latest time.Time
	files := []string{"state.json"}
	if j.Status() == "active" && j.state.Version >= 3 {
		files = append(files, entriesLogName)
	}
	for _, file := range files {
		if info, err := os.Lstat(filepath.Join(j.dir, file)); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}

func (j *Journal) Summary() Summary {
	return Summary{ID: filepath.Base(j.dir), Path: j.dir, Root: j.Root(), Status: j.Status(), Entries: len(j.state.Entries)}
}

// CheckIdle guards decisions based on the installed state. Recovering an
// active journal after reading the VDB can invalidate a replacement plan.
// Mutating callers must repeat this check while holding the VDB lock.
func CheckIdle(base, root string) error {
	active, err := ActiveForRoot(base, "--all-active", root)
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return fmt.Errorf("active package journal. Run arise recover status and review the pending operation before continuing")
	}
	return nil
}

// ActiveForRoot opens the requested journals without modifying them. Check
// every root before the first write, even when the store is shared.
func ActiveForRoot(base, id, root string) ([]*Journal, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("journal: expected absolute root, got %q", root)
	}
	var dirs []string
	if id == "--all-active" {
		entries, err := os.ReadDir(base)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("journal: list operations: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				dirs = append(dirs, entry.Name())
			}
		}
	} else {
		if id == "" || filepath.Base(id) != id || id == "." || id == ".." {
			return nil, fmt.Errorf("journal: invalid operation identifier %q", id)
		}
		dirs = []string{id}
	}
	var selected []*Journal
	for _, name := range dirs {
		path := filepath.Join(base, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("journal: expected directory %q", path)
		}
		op, err := Open(path)
		if err != nil {
			return nil, err
		}
		if op.Status() != "active" {
			if id != "--all-active" {
				return nil, fmt.Errorf("journal: operation %s is %s, not active", name, op.Status())
			}
			continue
		}
		if op.Root() != filepath.Clean(root) {
			return nil, fmt.Errorf("journal: operation %s belongs to root %q, requested %q", name, op.Root(), root)
		}
		selected = append(selected, op)
	}
	return selected, nil
}

func Begin(base, root string) (*Journal, error) {
	return begin(base, root, false)
}

// BeginLiveRoot is the deliberately explicit entry point for a transaction
// rooted at /. Callers must independently enforce plan authorization and
// lifecycle eligibility before using it.
func BeginLiveRoot(base string) (*Journal, error) {
	return begin(base, string(filepath.Separator), true)
}

func begin(base, root string, allowLiveRoot bool) (*Journal, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root = filepath.Clean(root)
	if root == string(filepath.Separator) && !allowLiveRoot {
		return nil, fmt.Errorf("journal: refusing filesystem root transaction")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return nil, fmt.Errorf("journal: create base: %w", err)
	}
	dir, err := os.MkdirTemp(base, "operation-")
	if err != nil {
		return nil, fmt.Errorf("journal: create operation: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "backups"), 0o700); err != nil {
		return nil, fmt.Errorf("journal: create backups directory: %w", err)
	}
	logFile, err := os.OpenFile(filepath.Join(dir, entriesLogName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("journal: create capture log: %w", err)
	}
	if err = logFile.Sync(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("journal: sync capture log: %w", err)
	}
	if err := logFile.Close(); err != nil {
		return nil, fmt.Errorf("journal: close capture log: %w", err)
	}
	j := &Journal{dir: dir, state: State{Version: Version, Status: "active", Root: root, LiveRoot: allowLiveRoot}, captured: make(map[string]bool), io: systemJournalIO}
	if err := j.persist(); err != nil {
		return nil, err
	}
	return j, nil
}

func Open(dir string) (*Journal, error) { return openOperation(dir, false) }

// OpenFinished rejects active transactions before touching their capture log.
func OpenFinished(dir string) (*Journal, error) { return openOperation(dir, true) }

func openOperation(dir string, finishedOnly bool) (*Journal, error) {
	data, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		return nil, fmt.Errorf("journal: read state: %w", err)
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("journal: decode state: %w", err)
	}
	if (state.Version < 1 || state.Version > Version) || state.Root == "" || !filepath.IsAbs(state.Root) || (filepath.Clean(state.Root) == string(filepath.Separator) && !state.LiveRoot) || (filepath.Clean(state.Root) != string(filepath.Separator) && state.LiveRoot) {
		return nil, fmt.Errorf("journal: invalid state")
	}
	if finishedOnly && state.Status == "active" {
		return nil, fmt.Errorf("active package journal. Run arise recover status before cleanup")
	}
	inlineEntries := len(state.Entries)
	if state.Version >= 3 && state.Status == "active" {
		logged, err := readEntryLog(dir)
		if err != nil {
			return nil, err
		}
		state.Entries = append(state.Entries, logged...)
	}
	if err := validateStateEntries(state); err != nil {
		return nil, err
	}
	j := &Journal{dir: dir, state: state, inlineEntries: inlineEntries, captured: make(map[string]bool), io: systemJournalIO}
	for _, entry := range state.Entries {
		j.captured[entry.Path] = true
	}
	return j, nil
}

func validateStateEntries(state State) error {
	switch state.Status {
	case "active", "committed", "rolled-back":
	default:
		return fmt.Errorf("journal: invalid status %q", state.Status)
	}
	seen := make(map[string]bool, len(state.Entries))
	for index, entry := range state.Entries {
		if entry.Path == "" || filepath.IsAbs(entry.Path) || filepath.Clean(entry.Path) != entry.Path ||
			entry.Path == ".." || strings.HasPrefix(entry.Path, ".."+string(filepath.Separator)) {
			return fmt.Errorf("journal: invalid entry %d path %q", index+1, entry.Path)
		}
		if seen[entry.Path] {
			return fmt.Errorf("journal: duplicate entry path %q", entry.Path)
		}
		seen[entry.Path] = true
		if state.Version < 6 && (entry.Times != nil || entry.XattrsComplete) {
			return fmt.Errorf("journal: unexpected version 6 metadata for entry %d", index+1)
		}
		if entry.Times != nil {
			if len(entry.Times) != 2 || entry.ATime != 0 || entry.MTime != 0 {
				return fmt.Errorf("journal: invalid timestamp pair for entry %d", index+1)
			}
			for _, ts := range entry.Times {
				if ts.Nsec < 0 || ts.Nsec >= 1e9 {
					return fmt.Errorf("journal: invalid nanoseconds for entry %d", index+1)
				}
			}
		}
		switch entry.Kind {
		case "absent", "absent-tree", "directory", "symlink":
			if entry.Backup != "" {
				return fmt.Errorf("journal: entry %d kind %s has backup", index+1, entry.Kind)
			}
		case "file":
			backup := filepath.Clean(entry.Backup)
			relative, err := filepath.Rel("backups", backup)
			if entry.Backup == "" || filepath.IsAbs(entry.Backup) || backup != entry.Backup || err != nil ||
				relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return fmt.Errorf("journal: invalid entry %d backup %q", index+1, entry.Backup)
			}
		default:
			return fmt.Errorf("journal: invalid entry %d kind %q", index+1, entry.Kind)
		}
	}
	return nil
}

func (j *Journal) Dir() string    { return j.dir }
func (j *Journal) Status() string { return j.state.Status }
func (j *Journal) Root() string   { return j.state.Root }
func (j *Journal) LiveRoot() bool { return j.state.LiveRoot }

// Caller holds j.mu. An uncertain state publication can be retried or
// rolled back, but additional writes might be hidden by a terminal marker.
func (j *Journal) canCapture(action string) error {
	if j.state.Status != "active" {
		return fmt.Errorf("journal: %s on %s operation", action, j.state.Status)
	}
	if j.needsActive {
		return fmt.Errorf("journal: cannot %s after failed state sync", action)
	}
	return nil
}

// Capture durably records a path's preimage before its first mutation.
func (j *Journal) Capture(path string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.canCapture("capture"); err != nil {
		return err
	}
	resolved, relative, err := j.confined(path)
	if err != nil {
		return err
	}
	if j.captured[relative] || j.coveredByAbsentTree(relative) {
		return nil
	}
	entry, backupCreated, err := j.prepareEntry(resolved, relative, len(j.state.Entries))
	if err != nil {
		return err
	}
	if backupCreated {
		if err := syncFilesystem(j.dir); err != nil {
			return fmt.Errorf("journal: sync backup for %s: %w", resolved, err)
		}
	}
	j.state.Entries = append(j.state.Entries, entry)
	if err := j.appendEntries([]Entry{entry}); err != nil {
		j.state.Entries = j.state.Entries[:len(j.state.Entries)-1]
		return err
	}
	j.captured[relative] = true
	return nil
}

// CaptureBatch publishes a group of preimages with one capture-log durability
// barrier. Callers must not mutate any path in the batch until this method
// returns successfully. Regular-file backup contents are synced individually;
// their directory entries and the write-ahead records are each grouped.
func (j *Journal) CaptureBatch(paths []string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.canCapture("capture batch"); err != nil {
		return err
	}
	start := len(j.state.Entries)
	var entries []Entry
	var relatives []string
	backupCreated := false
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		resolved, relative, err := j.confined(path)
		if err != nil {
			return err
		}
		if j.captured[relative] || j.coveredByAbsentTree(relative) || seen[relative] {
			continue
		}
		entry, backedUp, err := j.prepareEntry(resolved, relative, start+len(entries))
		if err != nil {
			return err
		}
		entries = append(entries, entry)
		relatives = append(relatives, relative)
		seen[relative] = true
		backupCreated = backupCreated || backedUp
	}
	if len(entries) == 0 {
		return nil
	}
	if backupCreated {
		if err := syncFilesystem(j.dir); err != nil {
			return fmt.Errorf("journal: sync batch backups: %w", err)
		}
	}
	j.state.Entries = append(j.state.Entries, entries...)
	if err := j.appendEntries(entries); err != nil {
		j.state.Entries = j.state.Entries[:start]
		return err
	}
	for _, relative := range relatives {
		j.captured[relative] = true
	}
	return nil
}

func (j *Journal) coveredByAbsentTree(relative string) bool {
	relative = filepath.Clean(relative)
	for _, entry := range j.state.Entries {
		if entry.Kind != "absent-tree" || entry.Path == relative {
			continue
		}
		inside, err := filepath.Rel(entry.Path, relative)
		if err == nil && inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (j *Journal) prepareEntry(resolved, relative string, index int) (Entry, bool, error) {
	entry := Entry{Path: relative, Kind: "absent"}
	info, err := os.Lstat(resolved)
	if err != nil && !os.IsNotExist(err) {
		return Entry{}, false, fmt.Errorf("journal: inspect %s: %w", resolved, err)
	}
	backupCreated := false
	if err == nil {
		entry.Mode = info.Mode()
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			entry.UID, entry.GID = stat.Uid, stat.Gid
			entry.Dev, entry.Ino, entry.Nlink = uint64(stat.Dev), stat.Ino, uint64(stat.Nlink)
			entry.Times = []unix.Timespec{unix.Timespec(stat.Atim), unix.Timespec(stat.Mtim)}
		}
		entry.Xattrs, entry.XattrsComplete, err = readXattrs(resolved)
		if err != nil {
			return Entry{}, false, fmt.Errorf("journal: capture xattrs %s: %w", resolved, err)
		}
		switch {
		case info.Mode().IsRegular():
			entry.Kind = "file"
			entry.Backup = fmt.Sprintf("backups/%08d", index)
			if err := copyFile(resolved, filepath.Join(j.dir, entry.Backup), info.Mode(), info.Size() >= 65536); err != nil {
				return Entry{}, false, fmt.Errorf("journal: back up %s: %w", resolved, err)
			}
			backupCreated = true
		case info.IsDir():
			entry.Kind = "directory"
		case info.Mode()&os.ModeSymlink != 0:
			entry.Kind = "symlink"
			entry.Link, err = os.Readlink(resolved)
			if err != nil {
				return Entry{}, false, fmt.Errorf("journal: read link %s: %w", resolved, err)
			}
		default:
			return Entry{}, false, fmt.Errorf("journal: unsupported preimage type at %s", resolved)
		}
	}
	return entry, backupCreated, nil
}

// CaptureAbsentTree durably records that path does not exist before a
// transaction creates an entire subtree there. Descendants must be created
// only by the same serialized transaction. Rollback can then remove the tree
// from this single write-ahead record instead of recording every absent child.
func (j *Journal) CaptureAbsentTree(path string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.canCapture("capture absent tree"); err != nil {
		return err
	}
	resolved, relative, err := j.confined(path)
	if err != nil {
		return err
	}
	if j.captured[relative] {
		return nil
	}
	if _, err := os.Lstat(resolved); err == nil {
		return fmt.Errorf("journal: absent tree root exists: %s", resolved)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("journal: inspect absent tree root %s: %w", resolved, err)
	}
	entry := Entry{Path: relative, Kind: "absent-tree"}
	j.state.Entries = append(j.state.Entries, entry)
	if err := j.appendEntries([]Entry{entry}); err != nil {
		j.state.Entries = j.state.Entries[:len(j.state.Entries)-1]
		return err
	}
	j.captured[relative] = true
	return nil
}

// appendEntries publishes durable capture records without rewriting the
// complete transaction state. The caller has already synced regular-file
// backups, and no filesystem mutation may occur until this batch is synced.
func (j *Journal) appendEntries(entries []Entry) error {
	if j.state.Version != Version {
		return fmt.Errorf("journal: recover version %d before starting another transaction", j.state.Version)
	}
	path := filepath.Join(j.dir, entriesLogName)
	file, err := j.io.openFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("journal: open capture log: %w", err)
	}
	writer := bufio.NewWriterSize(file, 256*1024)
	for _, entry := range entries {
		data, marshalErr := json.Marshal(entry)
		if marshalErr != nil {
			err = marshalErr
			break
		}
		if _, writeErr := writer.Write(append(data, '\n')); writeErr != nil {
			err = writeErr
			break
		}
	}
	if err == nil {
		err = writer.Flush()
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("journal: append capture log: %w", err)
	}
	return nil
}

func readEntryLog(dir string) ([]Entry, error) {
	path := filepath.Join(dir, entriesLogName)
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("journal: open capture log: %w", err)
	}
	defer file.Close()
	var entries []Entry
	reader := bufio.NewReaderSize(file, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if readErr == io.EOF {
			// Capture does not return (and mutation therefore cannot begin) until
			// the newline-terminated record is synced. A torn final record is safe
			// to ignore during crash recovery.
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("journal: read capture log: %w", readErr)
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var entry Entry
		if err := json.Unmarshal(line, &entry); err != nil {
			return nil, fmt.Errorf("journal: decode capture log entry %d: %w", len(entries)+1, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// CaptureTree records every existing entry below path without following
// symlinks. WalkDir's lexical order makes the journal deterministic.
func (j *Journal) CaptureTree(path string) error {
	resolved, _, err := j.confined(path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(resolved); os.IsNotExist(err) {
		return j.Capture(resolved)
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(resolved, func(current string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return j.Capture(current)
	})
}

// RemoveTree removes a captured tree from leaves to root. Every removal is
// recoverable because CaptureTree is durably complete before mutation begins.
func (j *Journal) RemoveTree(path string) error {
	resolved, _, err := j.confined(path)
	if err != nil {
		return err
	}
	if err := j.CaptureTree(resolved); err != nil {
		return err
	}
	var paths []string
	if err := filepath.WalkDir(resolved, func(current string, _ os.DirEntry, walkErr error) error {
		if os.IsNotExist(walkErr) {
			return nil
		}
		if walkErr != nil {
			return walkErr
		}
		paths = append(paths, current)
		return nil
	}); err != nil && !os.IsNotExist(err) {
		return err
	}
	for index := len(paths) - 1; index >= 0; index-- {
		if err := os.Remove(paths[index]); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("journal: remove %s: %w", paths[index], err)
		}
	}
	return nil
}

func (j *Journal) Commit() error { return j.commit(false) }

// CommitPackage keeps the preimages until the caller completes its hooks.
func (j *Journal) CommitPackage() error { return j.commit(true) }

func (j *Journal) commit(pkg bool) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.Status != "active" {
		return fmt.Errorf("journal: commit on %s operation", j.state.Status)
	}
	j.state.Package = pkg
	j.state.Status = "committed"
	if err := j.persist(); err != nil {
		j.state.Status = "active"
		j.state.Package = false
		return err
	}
	if pkg {
		j.committedFile, _ = os.Lstat(filepath.Join(j.dir, "state.json"))
	}
	return nil
}

// RecoverActive rolls back durable operations that did not reach commit.
func RecoverActive(base, root string) ([]string, error) {
	operations, err := ActiveForRoot(base, "--all-active", root)
	if err != nil {
		return nil, err
	}
	var recovered []string
	for _, operation := range operations {
		if err := operation.Rollback(); err != nil {
			return recovered, fmt.Errorf("journal: recover %s: %w", operation.Dir(), err)
		}
		recovered = append(recovered, operation.Dir())
	}
	return recovered, nil
}

func (j *Journal) Rollback() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.Status == "rolled-back" {
		return nil
	}
	if j.state.Status == "committed" {
		return fmt.Errorf("journal: committed operation cannot roll back")
	}
	// The last terminal rename may have succeeded even if syncing its
	// directory failed. Ensure a crash during restore remains recoverable.
	if j.needsActive {
		if err := j.persist(); err != nil {
			return fmt.Errorf("journal: cannot reactivate before rollback: %w", err)
		}
	}
	for index := len(j.state.Entries) - 1; index >= 0; index-- {
		entry := j.state.Entries[index]
		target, _, err := j.confined(filepath.Join(j.state.Root, entry.Path))
		if err != nil {
			return err
		}
		if err := restore(j.dir, target, entry); err != nil {
			return fmt.Errorf("journal: restore %s: %w", target, err)
		}
	}
	j.state.Status = "rolled-back"
	if err := j.persist(); err != nil {
		j.state.Status = "active"
		return err
	}
	return nil
}

func (j *Journal) confined(path string) (string, string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	abs = filepath.Clean(abs)
	relative, err := filepath.Rel(j.state.Root, abs)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", "", fmt.Errorf("journal: path %s escapes transaction root %s", abs, j.state.Root)
	}
	parts := strings.Split(relative, string(filepath.Separator))
	if len(parts) <= 1 {
		return abs, relative, nil
	}
	// Resolve ancestor symlinks component-by-component while deliberately not
	// following the final component: Capture must be able to journal a symlink
	// itself. Canonicalizing ancestors makes merged-usr paths such as
	// /lib/udev -> /usr/lib/udev journal and roll back the actual target.
	queue := append([]string(nil), parts[:len(parts)-1]...)
	final := parts[len(parts)-1]
	current := j.state.Root
	links := 0
	for len(queue) > 0 {
		part := queue[0]
		queue = queue[1:]
		if part == "" || part == "." {
			continue
		}
		candidate := filepath.Join(current, part)
		info, statErr := os.Lstat(candidate)
		if os.IsNotExist(statErr) {
			current = candidate
			for _, remainder := range queue {
				current = filepath.Join(current, remainder)
			}
			break
		}
		if statErr != nil {
			return "", "", fmt.Errorf("journal: inspect ancestor %s: %w", candidate, statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			links++
			if links > 255 {
				return "", "", fmt.Errorf("journal: too many symlink ancestors resolving %s", abs)
			}
			target, err := os.Readlink(candidate)
			if err != nil {
				return "", "", fmt.Errorf("journal: read ancestor link %s: %w", candidate, err)
			}
			if filepath.IsAbs(target) {
				if j.state.Root != string(filepath.Separator) {
					return "", "", fmt.Errorf("journal: absolute symlink ancestor %s is unsafe outside a live-root transaction", candidate)
				}
				current = j.state.Root
				target = strings.TrimPrefix(filepath.Clean(target), string(filepath.Separator))
			} else {
				current = filepath.Dir(candidate)
			}
			targetAbs := filepath.Clean(filepath.Join(current, target))
			targetRelative, err := filepath.Rel(j.state.Root, targetAbs)
			if err != nil || targetRelative == ".." || strings.HasPrefix(targetRelative, ".."+string(filepath.Separator)) || filepath.IsAbs(targetRelative) {
				return "", "", fmt.Errorf("journal: symlink ancestor %s escapes transaction root %s", candidate, j.state.Root)
			}
			current = j.state.Root
			queue = append(strings.Split(targetRelative, string(filepath.Separator)), queue...)
			continue
		}
		current = candidate
	}
	resolved := filepath.Join(current, final)
	resolvedRelative, err := filepath.Rel(j.state.Root, resolved)
	if err != nil || resolvedRelative == ".." || strings.HasPrefix(resolvedRelative, ".."+string(filepath.Separator)) || filepath.IsAbs(resolvedRelative) {
		return "", "", fmt.Errorf("journal: resolved path %s escapes transaction root %s", resolved, j.state.Root)
	}
	return resolved, resolvedRelative, nil
}

func (j *Journal) persist() error {
	state := j.state
	if state.Status == "active" && state.Version >= 3 {
		// Open appends the durable log for active journals only.
		state.Entries = state.Entries[:j.inlineEntries]
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	temporary := filepath.Join(j.dir, "state.json.tmp")
	file, err := j.io.openFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("journal: create state: %w", err)
	}
	if _, err = file.Write(append(data, '\n')); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("journal: write state: %w", err)
	}
	if err := j.io.rename(temporary, filepath.Join(j.dir, "state.json")); err != nil {
		return fmt.Errorf("journal: publish state: %w", err)
	}
	if err := j.io.syncDirectory(j.dir); err != nil {
		j.needsActive = true
		return err
	}
	j.needsActive = false
	return nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	err = directory.Sync()
	closeErr := directory.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func syncFilesystem(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	err = unix.Syncfs(int(file.Fd()))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (entry Entry) fileTimes() []unix.Timespec {
	if entry.Times != nil {
		return entry.Times
	}
	if entry.ATime == 0 && entry.MTime == 0 {
		return nil
	}
	return []unix.Timespec{unix.NsecToTimespec(entry.ATime), unix.NsecToTimespec(entry.MTime)}
}

// A failed merge can leave a read-only mount point untouched. Replaying
// ownership or timestamps there would prevent recovery of earlier entries.
func directoryMatches(target string, info os.FileInfo, entry Entry) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	times := entry.fileTimes()
	if !ok || info.Mode() != entry.Mode || stat.Uid != entry.UID || stat.Gid != entry.GID ||
		times == nil || unix.Timespec(stat.Atim) != times[0] || unix.Timespec(stat.Mtim) != times[1] {
		return false
	}
	attrs, _, err := readXattrs(target)
	return err == nil && reflect.DeepEqual(attrs, entry.Xattrs)
}

func restore(journalDir, target string, entry Entry) error {
	if entry.Kind == "absent-tree" {
		// The transaction lock prevents another package merge from adding an
		// unrelated path below this newly-created root before commit.
		return os.RemoveAll(target)
	}
	info, err := os.Lstat(target)
	restoreFileInPlace := false
	if err == nil && entry.Kind == "file" && info.Mode().IsRegular() && entry.Dev != 0 && entry.Ino != 0 {
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			restoreFileInPlace = uint64(stat.Dev) == entry.Dev && stat.Ino == entry.Ino
		}
	}
	if err == nil {
		if info.IsDir() && entry.Kind == "directory" {
			if directoryMatches(target, info, entry) {
				return nil
			}
		} else if restoreFileInPlace {
			// Preserve the original inode so every pre-existing hard-link alias sees
			// the restored bytes and retains its topology.
		} else if err := os.Remove(target); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	switch entry.Kind {
	case "absent":
		return nil
	case "directory":
		if err := os.MkdirAll(target, entry.Mode.Perm()); err != nil {
			return err
		}
	case "symlink":
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(entry.Link, target); err != nil {
			return err
		}
	case "file":
		if err := copyFile(filepath.Join(journalDir, entry.Backup), target, entry.Mode, false); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown entry kind %q", entry.Kind)
	}
	if entry.Kind == "symlink" {
		if err := os.Lchown(target, int(entry.UID), int(entry.GID)); err != nil {
			return err
		}
	} else {
		if err := os.Chown(target, int(entry.UID), int(entry.GID)); err != nil {
			return err
		}
	}
	if err := writeXattrs(target, entry.Xattrs, entry.XattrsComplete); err != nil {
		return err
	}
	// Chown and security xattr updates may clear set-ID bits, so mode is the
	// final metadata operation for regular files and directories.
	if entry.Kind != "symlink" {
		if err := os.Chmod(target, entry.Mode.Perm()|entry.Mode&os.ModeSetuid|entry.Mode&os.ModeSetgid|entry.Mode&os.ModeSticky); err != nil {
			return err
		}
	}
	if times := entry.fileTimes(); times != nil {
		flags := 0
		if entry.Kind == "symlink" {
			flags = unix.AT_SYMLINK_NOFOLLOW
		}
		if err := unix.UtimesNanoAt(unix.AT_FDCWD, target, times, flags); err != nil {
			return err
		}
	}
	return nil
}

func listXattrs(path string) ([]string, bool, error) {
	size, err := unix.Llistxattr(path, nil)
	if err == unix.ENOTSUP {
		return nil, false, nil
	}
	if err != nil || size == 0 {
		return nil, err == nil, err
	}
	buffer := make([]byte, size)
	size, err = unix.Llistxattr(path, buffer)
	if err != nil {
		return nil, false, err
	}
	var names []string
	for _, name := range strings.Split(string(buffer[:size]), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, true, nil
}

func readXattrs(path string) ([]Xattr, bool, error) {
	names, supported, err := listXattrs(path)
	if err != nil || !supported {
		return nil, false, err
	}
	var result []Xattr
	for _, name := range names {
		// JSON replaces invalid UTF-8, which would rename the attribute on recovery.
		if !utf8.ValidString(name) {
			return nil, false, fmt.Errorf("unrepresentable attribute name %q", name)
		}
		size, err := unix.Lgetxattr(path, name, nil)
		if err != nil {
			return nil, false, err
		}
		value := make([]byte, size)
		if size != 0 {
			n, err := unix.Lgetxattr(path, name, value)
			if err != nil {
				return nil, false, err
			}
			value = value[:n]
		}
		result = append(result, Xattr{Name: name, Value: value})
	}
	return result, true, nil
}

// Reused directories and hard-linked files can retain attributes
// introduced by the failed operation. Only a complete snapshot authorizes
// removal. Legacy records are replayed with their original additive rules.
func writeXattrs(path string, attributes []Xattr, complete bool) error {
	if complete {
		current, _, err := listXattrs(path)
		if err != nil {
			return fmt.Errorf("inspect xattrs on %s: %w", path, err)
		}
		saved := make(map[string]bool, len(attributes))
		for _, attr := range attributes {
			saved[attr.Name] = true
		}
		for _, name := range current {
			if !saved[name] {
				if err := unix.Lremovexattr(path, name); err != nil && err != unix.ENODATA {
					return fmt.Errorf("remove added xattr %s on %s: %w", name, path, err)
				}
			}
		}
	}
	for _, attribute := range attributes {
		if err := unix.Lsetxattr(path, attribute.Name, attribute.Value, 0); err != nil {
			return fmt.Errorf("restore xattr %s on %s: %w", attribute.Name, path, err)
		}
	}
	return nil
}

func copyFile(source, destination string, mode os.FileMode, clone bool) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	// Reflinks preserve independent contents even if the original inode is
	// subsequently modified in place. Never hard-link a live payload.
	if clone && unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil {
		return out.Close()
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
