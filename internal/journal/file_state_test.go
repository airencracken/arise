//go:build linux

package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRollbackFileState(t *testing.T) {
	for _, kind := range []string{"file", "directory", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "item")
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "file":
				check(os.WriteFile(file, []byte("original"), 0600))
			case "directory":
				check(os.Mkdir(file, 0700))
			case "symlink":
				check(os.Symlink("absent", file))
			}
			if kind != "symlink" {
				check(unix.Setxattr(file, "user.saved", []byte("old"), 0))
				check(unix.Setxattr(file, "user.empty", nil, 0))
			}
			check(unix.UtimesNanoAt(unix.AT_FDCWD, file, []unix.Timespec{{}, {}}, unix.AT_SYMLINK_NOFOLLOW))
			j, err := Begin(t.TempDir(), root)
			check(err)
			check(j.Capture(file))
			if kind != "symlink" {
				check(unix.Setxattr(file, "user.saved", []byte("new"), 0))
				check(unix.Setxattr(file, "user.added", []byte("added"), 0))
				check(unix.Removexattr(file, "user.empty"))
			}
			check(unix.UtimesNanoAt(unix.AT_FDCWD, file, []unix.Timespec{{Sec: 60}, {Sec: 90}}, unix.AT_SYMLINK_NOFOLLOW))
			reopened, err := Open(j.Dir())
			check(err)
			check(reopened.Rollback())
			var st unix.Stat_t
			check(unix.Lstat(file, &st))
			if st.Atim.Nano() != 0 || st.Mtim.Nano() != 0 {
				t.Errorf("lost epoch times: atime=%v mtime=%v", st.Atim, st.Mtim)
			}
			if kind == "symlink" {
				return
			}
			if _, err := unix.Getxattr(file, "user.added", nil); !errors.Is(err, unix.ENODATA) {
				t.Errorf("incoming attribute survived: %v", err)
			}
			for name, want := range map[string]string{"user.saved": "old", "user.empty": ""} {
				var buf [8]byte
				n, err := unix.Getxattr(file, name, buf[:])
				check(err)
				if string(buf[:n]) != want {
					t.Errorf("restored attribute %s = %q", name, buf[:n])
				}
			}
		})
	}
}

func TestRollbackLegacyFileState(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "shared")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.local", []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	entry := Entry{Kind: "directory", Path: "shared", Mode: os.ModeDir | 0755, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), ATime: 1, MTime: 1234567890123}
	writeJournalState(t, dir, State{Version: 5, Status: "active", Root: root, Entries: []Entry{entry}})
	j, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(filepath.Join(root, "other")); err == nil {
		t.Fatal("appended a new record to a legacy journal")
	}
	j, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Rollback(); err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	if st.Atim.Nano() != entry.ATime || st.Mtim.Nano() != entry.MTime {
		t.Errorf("legacy times %v %v", st.Atim, st.Mtim)
	}
	if n, err := unix.Getxattr(path, "user.local", nil); err != nil || n != 1 {
		t.Fatalf("lost an unrecorded attribute on legacy replay: %d %v", n, err)
	}
}

func TestRejectInvalidFileState(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	for _, ts := range []unix.Timespec{{Nsec: -1}, {Nsec: 1e9}, {Nsec: unix.UTIME_NOW}, {Nsec: unix.UTIME_OMIT}} {
		entry := Entry{Kind: "directory", Path: "shared", Times: []unix.Timespec{{}, ts}}
		writeJournalState(t, dir, State{Version: Version, Status: "active", Root: root, Entries: []Entry{entry}})
		if _, err := Open(dir); err == nil {
			t.Errorf("accepted invalid timestamp %v", ts)
		}
	}
	for _, times := range [][]unix.Timespec{{{}}, {{}, {}, {}}} {
		entry := Entry{Kind: "directory", Path: "shared", Times: times}
		writeJournalState(t, dir, State{Version: Version, Status: "active", Root: root, Entries: []Entry{entry}})
		if _, err := Open(dir); err == nil {
			t.Errorf("accepted %d timestamps", len(times))
		}
	}
	entry := Entry{Kind: "directory", Path: "shared", XattrsComplete: true}
	writeJournalState(t, dir, State{Version: 5, Status: "active", Root: root, Entries: []Entry{entry}})
	if _, err := Open(dir); err == nil {
		t.Error("legacy journal authorized xattr removal")
	}
	path := filepath.Join(root, "shared")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.\xff", nil, 0); err != nil {
		t.Fatal(err)
	}
	j, err := Begin(t.TempDir(), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(path); err == nil {
		t.Fatal("captured an attribute name that cannot round trip through JSON")
	}
}
