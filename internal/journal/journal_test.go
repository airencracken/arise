package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type failingJournalFile struct {
	journalFile
	stage string
}

func (f failingJournalFile) Write(data []byte) (int, error) {
	if f.stage == "write" {
		return 0, errors.New("injected write failure")
	}
	return f.journalFile.Write(data)
}

func (f failingJournalFile) Sync() error {
	if f.stage == "sync" {
		return errors.New("injected sync failure")
	}
	return f.journalFile.Sync()
}

func (f failingJournalFile) Close() error {
	err := f.journalFile.Close()
	if f.stage == "close" {
		return errors.New("injected close failure")
	}
	return err
}

func faultJournalIO(stage string) journalIO {
	return journalIO{
		openFile: func(path string, flag int, mode os.FileMode) (journalFile, error) {
			if stage == "open" {
				return nil, errors.New("injected open failure")
			}
			file, err := os.OpenFile(path, flag, mode)
			if err != nil {
				return nil, err
			}
			return failingJournalFile{journalFile: file, stage: stage}, nil
		},
		rename: func(oldPath, newPath string) error {
			if stage == "rename" {
				return errors.New("injected rename failure")
			}
			return os.Rename(oldPath, newPath)
		},
		syncDirectory: func(path string) error {
			if stage == "directory sync" {
				return errors.New("injected directory sync failure")
			}
			return syncDirectory(path)
		},
	}
}

func TestCommitFaultsLeaveARecoverableDurableState(t *testing.T) {
	for _, stage := range []string{"open", "write", "sync", "close", "rename", "directory sync"} {
		t.Run(stage, func(t *testing.T) {
			journal, err := Begin(t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			journal.io = faultJournalIO(stage)
			if err := journal.Commit(); err == nil {
				t.Fatalf("Commit succeeded through injected %s failure", stage)
			}
			if journal.Status() != "active" {
				t.Fatalf("in-memory status = %q after failed commit", journal.Status())
			}

			reopened, err := Open(journal.Dir())
			if err != nil {
				t.Fatalf("failed commit left unreadable state: %v", err)
			}
			if reopened.Status() != "active" && reopened.Status() != "committed" {
				t.Fatalf("durable status = %q", reopened.Status())
			}

			journal.io = systemJournalIO
			if err := journal.Commit(); err != nil {
				t.Fatalf("commit retry after %s failure: %v", stage, err)
			}
			reopened, err = Open(journal.Dir())
			if err != nil || reopened.Status() != "committed" {
				t.Fatalf("retry durable status = %q, err = %v", reopened.Status(), err)
			}
		})
	}
}

func TestActiveJournalUsesAppendOnlyCaptureLog(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	const captures = 200
	for index := 0; index < captures; index++ {
		if err := operation.Capture(filepath.Join(root, "created", fmt.Sprintf("%04d", index))); err != nil {
			t.Fatal(err)
		}
	}

	stateData, err := os.ReadFile(filepath.Join(operation.Dir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state State
	if err := json.Unmarshal(stateData, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Entries) != 0 {
		t.Fatalf("active state snapshot grew to %d entries", len(state.Entries))
	}
	logData, err := os.ReadFile(filepath.Join(operation.Dir(), entriesLogName))
	if err != nil {
		t.Fatal(err)
	}
	if got := bytes.Count(logData, []byte{'\n'}); got != captures {
		t.Fatalf("capture log records = %d, want %d", got, captures)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.state.Entries); got != captures {
		t.Fatalf("reopened entries = %d, want %d", got, captures)
	}
}

func TestRollbackInPlaceWritePreservesHardlinkTopology(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "root")
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(filepath.Join(tmp, "journals"), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(first); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(first, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := operation.Rollback(); err != nil {
		t.Fatal(err)
	}
	firstInfo, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	secondInfo, err := os.Stat(second)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(firstInfo, secondInfo) {
		t.Fatal("rollback broke the original hard-link relationship")
	}
	for _, path := range []string{first, second} {
		if got, err := os.ReadFile(path); err != nil || string(got) != "old" {
			t.Fatalf("%s=%q err=%v", path, got, err)
		}
	}
}

func TestOpenIgnoresTornFinalCaptureRecord(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(filepath.Join(root, "complete")); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(operation.Dir(), entriesLogName)
	file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"path":"torn`); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.state.Entries); got != 1 {
		t.Fatalf("reopened entries = %d, want 1", got)
	}
}

func TestOpenRejectsAdversarialStateEntryContracts(t *testing.T) {
	validFile := Entry{Path: "etc/value", Kind: "file", Backup: "backups/00000000"}
	tests := []struct {
		name    string
		status  string
		entries []Entry
		want    string
	}{
		{"unknown status", "recovering", nil, "invalid status"},
		{"empty path", "active", []Entry{{Kind: "absent"}}, "path"},
		{"absolute path", "active", []Entry{{Path: "/outside", Kind: "absent"}}, "path"},
		{"unclean path", "active", []Entry{{Path: "etc/../outside", Kind: "absent"}}, "path"},
		{"escaping path", "active", []Entry{{Path: "../outside", Kind: "absent"}}, "path"},
		{"unknown kind", "active", []Entry{{Path: "value", Kind: "socket"}}, "kind"},
		{"duplicate path", "active", []Entry{{Path: "value", Kind: "absent"}, {Path: "value", Kind: "file", Backup: "backups/00000000"}}, "duplicate"},
		{"file without backup", "active", []Entry{{Path: "value", Kind: "file"}}, "backup"},
		{"absolute backup", "active", []Entry{{Path: "value", Kind: "file", Backup: "/outside"}}, "backup"},
		{"escaping backup", "active", []Entry{{Path: "value", Kind: "file", Backup: "../outside"}}, "backup"},
		{"nested escaping backup", "active", []Entry{{Path: "value", Kind: "file", Backup: "backups/../../outside"}}, "backup"},
		{"backup on absent entry", "active", []Entry{{Path: "value", Kind: "absent", Backup: "backups/00000000"}}, "has backup"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root, dir := t.TempDir(), t.TempDir()
			status := test.status
			if status == "" {
				status = "active"
			}
			state := State{Version: Version, Status: status, Root: root, Entries: test.entries}
			writeJournalState(t, dir, state)
			if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Open error = %v, want substring %q", err, test.want)
			}
		})
	}

	t.Run("valid file control", func(t *testing.T) {
		root, dir := t.TempDir(), t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "backups"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, validFile.Backup), []byte("before"), 0o600); err != nil {
			t.Fatal(err)
		}
		writeJournalState(t, dir, State{Version: Version, Status: "committed", Root: root, Entries: []Entry{validFile}})
		if _, err := Open(dir); err != nil {
			t.Fatalf("valid control rejected: %v", err)
		}
	})
}

func TestAtomicityCorruptJournalIsRejectedBeforeRecoveryMutation(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.CaptureBatch([]string{first, second}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("after"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	logPath := filepath.Join(operation.Dir(), entriesLogName)
	file, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	corrupt, err := json.Marshal(Entry{Path: "invalid", Kind: "device"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(corrupt, '\n')); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	recovered, err := RecoverActive(base, root)
	if err == nil || !strings.Contains(err.Error(), "invalid entry") {
		t.Fatalf("RecoverActive error = %v", err)
	}
	if len(recovered) != 0 {
		t.Fatalf("corrupt recovery reported mutations: %v", recovered)
	}
	for _, path := range []string{first, second} {
		data, readErr := os.ReadFile(path)
		if readErr != nil || string(data) != "after" {
			t.Fatalf("%s changed before corrupt journal rejection: value=%q err=%v", path, data, readErr)
		}
	}
}

func TestMutationRepeatedCapturePreservesFirstPreimageExactlyOnce(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "value")
	if err := os.WriteFile(target, []byte("first"), 0o640); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("third"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.state.Entries) != 1 {
		t.Fatalf("repeated Capture recorded %d entries", len(reopened.state.Entries))
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "first" {
		t.Fatalf("rollback restored %q, err=%v", data, err)
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("rollback mode=%v err=%v", info, err)
	}
}

func writeJournalState(t *testing.T, dir string, state State) {
	t.Helper()
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkCaptureAbsent(b *testing.B) {
	root, base := b.TempDir(), b.TempDir()
	operation, err := Begin(base, root)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		if err := operation.Capture(filepath.Join(root, "created", fmt.Sprintf("%08d", index))); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCaptureAbsentTreeRollsBackAllCreatedDescendants(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "usr", "src", "linux-new")
	if err := operation.CaptureAbsentTree(tree); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tree, "drivers", "net"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "drivers", "net", "driver.c"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := operation.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tree); !os.IsNotExist(err) {
		t.Fatalf("new subtree remains after rollback: %v", err)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.state.Entries) != 1 || reopened.state.Entries[0].Kind != "absent-tree" {
		t.Fatalf("entries = %#v", reopened.state.Entries)
	}
}

func TestMutationAbsentTreeCoverageSkipsDescendantAfterUnrelatedPreimage(t *testing.T) {
	base := t.TempDir()
	root := t.TempDir()
	unrelated := filepath.Join(root, "existing.conf")
	if err := os.WriteFile(unrelated, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(unrelated); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(root, "created")
	if err := operation.CaptureAbsentTree(tree); err != nil {
		t.Fatal(err)
	}
	descendant := filepath.Join(tree, "nested", "value")
	if err := operation.Capture(descendant); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.state.Entries); got != 2 {
		t.Fatalf("covered descendant added a redundant journal entry: got %d entries, want 2", got)
	}
	if err := os.MkdirAll(filepath.Dir(descendant), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(descendant, []byte("created"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("rollback left captured absent tree behind: %v", err)
	}
	data, err := os.ReadFile(unrelated)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(unrelated)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "before" || info.Mode().Perm() != 0o640 {
		t.Fatalf("unrelated preimage changed: content %q mode %o", data, info.Mode().Perm())
	}
}

func TestAdversarialAbsentTreeCoverageDoesNotConsumePrefixSiblingOrDirectoryChild(t *testing.T) {
	t.Run("prefix sibling", func(t *testing.T) {
		operation, err := Begin(t.TempDir(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		tree := filepath.Join(operation.Root(), "service")
		if err := operation.CaptureAbsentTree(tree); err != nil {
			t.Fatal(err)
		}
		if err := operation.Capture(filepath.Join(operation.Root(), "service-backup", "value")); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(operation.Dir())
		if err != nil {
			t.Fatal(err)
		}
		if got := len(reopened.state.Entries); got != 2 {
			t.Fatalf("path-prefix sibling treated as descendant: got %d entries, want 2", got)
		}
	})

	t.Run("ordinary directory child", func(t *testing.T) {
		root := t.TempDir()
		directory := filepath.Join(root, "existing")
		if err := os.Mkdir(directory, 0o750); err != nil {
			t.Fatal(err)
		}
		operation, err := Begin(t.TempDir(), root)
		if err != nil {
			t.Fatal(err)
		}
		if err := operation.Capture(directory); err != nil {
			t.Fatal(err)
		}
		if err := operation.Capture(filepath.Join(directory, "value")); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(operation.Dir())
		if err != nil {
			t.Fatal(err)
		}
		if got := len(reopened.state.Entries); got != 2 {
			t.Fatalf("ordinary directory incorrectly covered child: got %d entries, want 2", got)
		}
	})
}

func TestCaptureAbsentTreeRefusesExistingPath(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	tree := filepath.Join(root, "existing")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.CaptureAbsentTree(tree); err == nil {
		t.Fatal("CaptureAbsentTree accepted an existing path")
	}
}

func TestCaptureBatchReopensAndRollsBackMixedPreimages(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	existing := filepath.Join(root, "existing")
	created := filepath.Join(root, "created")
	if err := os.WriteFile(existing, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.CaptureBatch([]string{existing, created, existing}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(operation.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.state.Entries); got != 2 {
		t.Fatalf("batch entries=%d, want 2", got)
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "before" {
		t.Fatalf("existing preimage=%q err=%v", data, err)
	}
	if _, err := os.Lstat(created); !os.IsNotExist(err) {
		t.Fatalf("created path survived rollback: %v", err)
	}
}

func TestProcessDeathAtDurableBoundaries(t *testing.T) {
	if targetStage := os.Getenv("ARISE_JOURNAL_DEATH_STAGE"); targetStage != "" {
		root, base := os.Getenv("ARISE_TEST_ROOT"), os.Getenv("ARISE_TEST_JOURNALS")
		marker := os.Getenv("ARISE_TEST_MARKER")
		stop := func(stage string) {
			if stage != targetStage {
				return
			}
			if err := os.WriteFile(marker, []byte(stage), 0o600); err != nil {
				os.Exit(96)
			}
			select {}
		}
		operation, err := Begin(base, root)
		if err != nil {
			os.Exit(95)
		}
		stop("begin")
		existing, created := filepath.Join(root, "existing"), filepath.Join(root, "created")
		if err := operation.Capture(existing); err != nil {
			os.Exit(94)
		}
		stop("capture-existing")
		if err := os.WriteFile(existing, []byte("after"), 0o600); err != nil {
			os.Exit(93)
		}
		stop("mutate-existing")
		if err := operation.Capture(created); err != nil {
			os.Exit(92)
		}
		stop("capture-absent")
		if err := os.WriteFile(created, []byte("created"), 0o600); err != nil {
			os.Exit(91)
		}
		stop("mutate-absent")
		directory := filepath.Join(root, "directory")
		if err := operation.Capture(directory); err != nil {
			os.Exit(88)
		}
		stop("capture-directory")
		if err := os.Remove(directory); err != nil {
			os.Exit(87)
		}
		stop("mutate-directory")
		link := filepath.Join(root, "link")
		if err := operation.Capture(link); err != nil {
			os.Exit(86)
		}
		stop("capture-symlink")
		if err := os.Remove(link); err != nil {
			os.Exit(85)
		}
		if err := os.Symlink("created", link); err != nil {
			os.Exit(84)
		}
		stop("mutate-symlink")
		if err := operation.Commit(); err != nil {
			os.Exit(90)
		}
		stop("commit")
		os.Exit(89)
	}

	stages := []struct {
		name      string
		committed bool
	}{
		{name: "begin"},
		{name: "capture-existing"},
		{name: "mutate-existing"},
		{name: "capture-absent"},
		{name: "mutate-absent"},
		{name: "capture-directory"},
		{name: "mutate-directory"},
		{name: "capture-symlink"},
		{name: "mutate-symlink"},
		{name: "commit", committed: true},
	}
	for _, stage := range stages {
		stage := stage
		t.Run(stage.name, func(t *testing.T) {
			tmp := t.TempDir()
			root, base := filepath.Join(tmp, "root"), filepath.Join(tmp, "journals")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "existing"), []byte("before"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(root, "directory"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("existing", filepath.Join(root, "link")); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(tmp, "ready")
			command := exec.Command(os.Args[0], "-test.run=^TestProcessDeathAtDurableBoundaries$")
			command.Env = append(os.Environ(),
				"ARISE_JOURNAL_DEATH_STAGE="+stage.name, "ARISE_TEST_ROOT="+root,
				"ARISE_TEST_JOURNALS="+base, "ARISE_TEST_MARKER="+marker,
			)
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(marker); err == nil {
					break
				} else if !os.IsNotExist(err) {
					_ = command.Process.Kill()
					t.Fatal(err)
				}
				if time.Now().After(deadline) {
					_ = command.Process.Kill()
					t.Fatalf("child did not reach %s", stage.name)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := command.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err := command.Wait(); err == nil {
				t.Fatal("killed child exited successfully")
			}
			recovered, err := RecoverActive(base, root)
			if err != nil {
				t.Fatal(err)
			}
			if stage.committed {
				if len(recovered) != 0 {
					t.Fatalf("recovered committed journal: %v", recovered)
				}
				for path, want := range map[string]string{"existing": "after", "created": "created"} {
					data, err := os.ReadFile(filepath.Join(root, path))
					if err != nil || string(data) != want {
						t.Fatalf("committed %s=%q err=%v", path, data, err)
					}
				}
				if _, err := os.Lstat(filepath.Join(root, "directory")); !os.IsNotExist(err) {
					t.Fatalf("committed transaction retained directory: %v", err)
				}
				if target, err := os.Readlink(filepath.Join(root, "link")); err != nil || target != "created" {
					t.Fatalf("committed symlink=%q err=%v", target, err)
				}
				return
			}
			if len(recovered) != 1 {
				t.Fatalf("recovered journals = %v", recovered)
			}
			data, err := os.ReadFile(filepath.Join(root, "existing"))
			if err != nil || string(data) != "before" {
				t.Fatalf("restored existing=%q err=%v", data, err)
			}
			if _, err := os.Lstat(filepath.Join(root, "created")); !os.IsNotExist(err) {
				t.Fatalf("rollback retained created path: %v", err)
			}
			if info, err := os.Stat(filepath.Join(root, "directory")); err != nil || !info.IsDir() {
				t.Fatalf("rollback directory=%v err=%v", info, err)
			}
			if target, err := os.Readlink(filepath.Join(root, "link")); err != nil || target != "existing" {
				t.Fatalf("rollback symlink=%q err=%v", target, err)
			}
		})
	}
}

func TestRollbackRestoresMetadataAndXattrs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "metadata")
	wantTime := time.Unix(1_700_000_000, 123_456_789)
	if err := os.WriteFile(path, []byte("before"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.arise-journal", []byte("preserved"), 0); err != nil {
		if err == unix.ENOTSUP {
			t.Skip("xattrs unsupported")
		}
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Removexattr(path, "user.arise-journal"); err != nil {
		t.Fatal(err)
	}
	if err := j.Rollback(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o750 {
		t.Fatalf("restored mode=%v", info.Mode())
	}
	if info.ModTime().UnixNano() != wantTime.UnixNano() {
		t.Fatalf("restored mtime=%v want=%v", info.ModTime(), wantTime)
	}
	value := make([]byte, 32)
	n, err := unix.Getxattr(path, "user.arise-journal", value)
	if err != nil || string(value[:n]) != "preserved" {
		t.Fatalf("restored xattr=%q err=%v", value[:max(n, 0)], err)
	}
}

func TestRollbackAfterReopenRestoresPreimages(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	existing := filepath.Join(root, "etc", "value")
	created := filepath.Join(root, "usr", "bin", "new")
	if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, created} {
		if err := j.Capture(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(existing, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(created), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(created, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(j.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "before" {
		t.Fatalf("restored existing=%q err=%v", data, err)
	}
	if info, err := os.Stat(existing); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("restored mode=%v err=%v", info, err)
	}
	if _, err := os.Lstat(created); !os.IsNotExist(err) {
		t.Fatalf("created path remains: %v", err)
	}
	if reopened.Status() != "rolled-back" {
		t.Fatalf("status=%s", reopened.Status())
	}
}

func TestCaptureRejectsEscapeAndRootTransaction(t *testing.T) {
	if _, err := Begin(t.TempDir(), string(filepath.Separator)); err == nil {
		t.Fatal("filesystem root accepted")
	}
	root := t.TempDir()
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "..", "escape")); err == nil {
		t.Fatal("escaping path accepted")
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "linked", "escape")); err == nil {
		t.Fatal("symlink-ancestor escape accepted")
	}
}

func TestCaptureAllowsConfinedRelativeSymlinkAncestor(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "usr", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("usr/lib", filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "usr", "lib", "value")
	if err := os.WriteFile(target, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "lib", "value")); err != nil {
		t.Fatal(err)
	}
	if got := j.state.Entries[0].Path; got != filepath.Join("usr", "lib", "value") {
		t.Fatalf("canonical journal path=%q", got)
	}
}

func TestMutationNestedRelativeSymlinkResolvesFromContainingDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "service"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "etc", "target"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../target", filepath.Join(root, "etc", "service", "active")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "etc", "target", "value")
	if err := os.WriteFile(target, []byte("before"), 0o640); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	throughLink := filepath.Join(root, "etc", "service", "active", "value")
	if err := operation.Capture(throughLink); err != nil {
		t.Fatal(err)
	}
	if len(operation.state.Entries) != 1 {
		t.Fatalf("captured %d entries, want 1", len(operation.state.Entries))
	}
	entry := operation.state.Entries[0]
	if entry.Path != filepath.Join("etc", "target", "value") || entry.Kind != "file" {
		t.Fatalf("nested relative link resolved to %#v", entry)
	}
	if err := os.WriteFile(target, []byte("after"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operation.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "before" {
		t.Fatalf("rollback target = %q, %v", data, err)
	}
}

func TestCaptureRejectsRelativeSymlinkCycle(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("b", filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "a", "value")); err == nil {
		t.Fatal("symlink cycle accepted")
	}
}

func TestCaptureRejectsAbsoluteSymlinkInDisposableRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("/usr/lib", filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "lib", "value")); err == nil {
		t.Fatal("absolute ancestor symlink accepted without live-root syscall confinement")
	}
}

func TestExplicitLiveRootJournalReopensAndRollsBackConfinedPath(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(t.TempDir(), "value")
	if err := os.WriteFile(target, []byte("before"), 0o644); err != nil {
		t.Fatal(err)
	}
	j, err := BeginLiveRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("after"), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(j.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "before" {
		t.Fatalf("restored=%q err=%v", data, err)
	}
}

func TestCommitIsDurableAndCannotRollback(t *testing.T) {
	j, err := Begin(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Commit(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(j.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Status() != "committed" {
		t.Fatalf("status=%s", reopened.Status())
	}
	if err := reopened.Rollback(); err == nil {
		t.Fatal("committed journal rolled back")
	}
}

func TestRecoverActiveRollsBackInterruptedOperation(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	target := filepath.Join(root, "payload")
	if err := os.WriteFile(target, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("interrupted"), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverActive(base, root)
	if err != nil || len(recovered) != 1 || recovered[0] != j.Dir() {
		t.Fatalf("recovered=%v err=%v", recovered, err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "before" {
		t.Fatalf("payload=%q err=%v", data, err)
	}
}

func TestListAndRollbackOneActiveJournal(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "payload")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	operation, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := operation.Capture(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	summaries, err := List(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 1 || summaries[0].Status != "active" || summaries[0].Entries != 1 {
		t.Fatalf("journal summaries = %#v", summaries)
	}
	selected, err := ActiveForRoot(base, summaries[0].ID, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected) != 1 {
		t.Fatalf("selected %d operations", len(selected))
	}
	if err := selected[0].Rollback(); err != nil {
		t.Fatal(err)
	}
	rolledBack := selected[0].Summary()
	if rolledBack.Status != "rolled-back" {
		t.Fatalf("rollback summary = %#v", rolledBack)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "old" {
		t.Fatalf("recovered payload = %q, error=%v", data, err)
	}
	if _, err := ActiveForRoot(base, summaries[0].ID, root); err == nil {
		t.Fatal("second rollback of inactive journal succeeded")
	}
	if _, err := ActiveForRoot(base, "../escape", root); err == nil {
		t.Fatal("path traversal journal identifier accepted")
	}
}

func TestRemoveTreeRollbackRestoresDirectory(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	tree := filepath.Join(root, "var", "db", "pkg", "cat", "pkg-1")
	if err := os.MkdirAll(filepath.Join(tree, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "CONTENTS"), []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("CONTENTS", filepath.Join(tree, "nested", "link")); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.RemoveTree(tree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(tree); !os.IsNotExist(err) {
		t.Fatalf("tree remains: %v", err)
	}
	reopened, err := Open(j.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.Rollback(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(tree, "CONTENTS"))
	if err != nil || string(data) != "old" {
		t.Fatalf("CONTENTS=%q err=%v", data, err)
	}
	link, err := os.Readlink(filepath.Join(tree, "nested", "link"))
	if err != nil || link != "CONTENTS" {
		t.Fatalf("link=%q err=%v", link, err)
	}
}

func TestMixedRootRecoveryRefusesBeforeWriting(t *testing.T) {
	base := t.TempDir()
	roots := []string{t.TempDir(), t.TempDir()}
	for _, root := range roots {
		op, err := Begin(base, root)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "new")
		if err := op.Capture(target); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := ActiveForRoot(base, filepath.Base(op.Dir()), t.TempDir()); err == nil {
			t.Fatal("accepted foreign root")
		}
	}
	for _, root := range roots {
		if applied, err := RecoverActive(base, root); err == nil || len(applied) != 0 {
			t.Fatalf("mixed roots: %v %v", applied, err)
		}
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, "new")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRollbackKeepsExistingDirectory(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("changed=%t", changed), func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "share")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			handle, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer handle.Close()
			before, err := handle.Stat()
			if err != nil {
				t.Fatal(err)
			}
			j, err := Begin(t.TempDir(), root)
			if err != nil {
				t.Fatal(err)
			}
			if err := j.Capture(dir); err != nil {
				t.Fatal(err)
			}
			if changed {
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(dir, time.Unix(1, 0), time.Unix(2, 0)); err != nil {
					t.Fatal(err)
				}
			}
			if err := j.Rollback(); err != nil {
				t.Fatal(err)
			}
			after, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(before, after) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("rollback replaced directory or failed to restore metadata")
			}
			if !changed && before.Sys().(*syscall.Stat_t).Ctim != after.Sys().(*syscall.Stat_t).Ctim {
				t.Fatal("rollback rewrote unchanged directory metadata")
			}
		})
	}
}

// A failed directory fsync can leave the terminal marker visible. A second
// failure must not allow a partial restore behind a "committed" marker.
func TestRollbackAfterCommitDirectorySyncFailure(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "payload")
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(contents string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != contents {
			t.Fatalf("payload %q, expected %q: %v", got, contents, err)
		}
	}
	write("old")
	j, err := Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(path); err != nil {
		t.Fatal(err)
	}
	write("new")
	j.io = faultJournalIO("directory sync")
	if err := j.Commit(); err == nil {
		t.Fatal("commit unexpectedly succeeded")
	}
	j.io = systemJournalIO
	if err := j.Capture(path); err == nil {
		t.Error("capture allowed behind a possibly committed marker")
	}
	if err := j.CaptureBatch([]string{path}); err == nil {
		t.Error("batch allowed behind a possibly committed marker")
	}
	if err := j.CaptureAbsentTree(filepath.Join(root, "new")); err == nil {
		t.Error("tree allowed behind a possibly committed marker")
	}
	j.io = faultJournalIO("rename")
	if err := j.Rollback(); err == nil {
		t.Fatal("expected reactivation failure")
	}
	check("new")
	j.io = faultJournalIO("directory sync")
	if err := j.Rollback(); err == nil {
		t.Fatal("expected reactivation sync failure")
	}
	check("new")
	reopened, err := Open(j.Dir())
	if err != nil || reopened.Status() != "active" || reopened.Summary().Entries != 1 {
		t.Fatalf("reopen after interrupted rollback: %v, %v", reopened, err)
	}
	if _, err := RecoverActive(base, root); err != nil {
		t.Fatal(err)
	}
	check("old")
	if ids, err := RecoverActive(base, root); err != nil || len(ids) != 0 {
		t.Fatalf("retried terminal operation: %v, %v", ids, err)
	}
}
