package journal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Payload describes disposable copies in one committed operation. Retain the
// authoritative state.json, including every recorded path and its metadata.
type Payload struct {
	Dir   string
	Bytes int64
	Files int
	state os.FileInfo
	files []payloadFile
}

type payloadFile struct {
	name string
	info os.FileInfo
}

func privateDir(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, fmt.Errorf("journal: expected a protected directory owned by the caller at %q", path)
	}
	return f, nil
}

// Pin the directory itself for unlinkat. A replacement symlink or bind mount
// must never cause a removal in a different tree.
func backupDir(op *os.File) (*os.File, error) {
	fd, err := unix.Openat2(int(op.Fd()), "backups", &unix.OpenHow{
		Flags:   unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_RDONLY,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return nil, fmt.Errorf("journal: open backup directory: %w", err)
	}
	f := os.NewFile(uintptr(fd), "backups")
	info, err := f.Stat()
	if err != nil || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, fmt.Errorf("journal: unsafe backups directory")
	}
	return f, nil
}

func samePayloadFile(dir *os.File, name string, info os.FileInfo) bool {
	var st unix.Stat_t
	if info == nil || !info.Mode().IsRegular() || unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
		return false
	}
	prev := info.Sys().(*syscall.Stat_t)
	return st.Ino == prev.Ino && uint64(st.Dev) == uint64(prev.Dev) && st.Ctim.Sec == prev.Ctim.Sec && st.Ctim.Nsec == prev.Ctim.Nsec && st.Nlink == 1
}

func (p Payload) open() (*os.File, error) {
	op, err := privateDir(p.Dir)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(int(op.Fd()), ".keep", &st, unix.AT_SYMLINK_NOFOLLOW); err != unix.ENOENT {
		op.Close()
		return nil, fmt.Errorf("journal: protected operation %q", p.Dir)
	}
	if !samePayloadFile(op, "state.json", p.state) {
		op.Close()
		return nil, fmt.Errorf("journal: state changed in %q", p.Dir)
	}
	return op, nil
}

// ReleasePackagePayload is best effort, only on the instance that successfully
// committed. A failed finalizer leaves the capture log and all copies intact.
func (j *Journal) ReleasePackagePayload() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.Status != "committed" || !j.state.Package || j.needsActive || j.committedFile == nil {
		return fmt.Errorf("journal: no durable package commit")
	}
	op, err := (Payload{Dir: j.dir, state: j.committedFile}).open()
	if err != nil {
		return err
	}
	defer op.Close()
	dir, err := backupDir(op)
	if err != nil {
		return err
	}
	defer dir.Close()
	// Once the log is gone, manual cleanup may reclaim any leftovers.
	if err := unix.Unlinkat(int(op.Fd()), entriesLogName, 0); err != nil {
		return err
	}
	for i, e := range j.state.Entries {
		if e.Backup == "" {
			continue
		}
		name := fmt.Sprintf("%08d", i)
		if e.Backup != "backups/"+name {
			continue
		}
		if err := unix.Unlinkat(int(dir.Fd()), name, 0); err != nil {
			return err
		}
	}
	// No recursion. A directory containing anything unexpected stays put.
	return unix.Unlinkat(int(op.Fd()), "backups", unix.AT_REMOVEDIR)
}

// InspectPayload returns only old, exclusively linked, canonical backup files.
// A retained capture log on a package commit means finalization is unconfirmed.
func (j *Journal) InspectPayload(ctx context.Context, before time.Time) (Payload, error) {
	var p Payload
	if j.Status() != "committed" {
		return p, nil
	}
	if _, err := os.Lstat(filepath.Join(j.dir, ".keep")); !os.IsNotExist(err) {
		return p, nil
	}
	if j.state.Package {
		if _, err := os.Lstat(filepath.Join(j.dir, "backups")); os.IsNotExist(err) {
			return p, nil
		}
		if _, err := os.Lstat(filepath.Join(j.dir, entriesLogName)); !os.IsNotExist(err) {
			return p, nil
		}
	}
	state, err := os.Lstat(filepath.Join(j.dir, "state.json"))
	if err != nil {
		return p, err
	}
	if !state.ModTime().Before(before) {
		return p, nil
	}
	p.Dir, p.state = j.dir, state
	op, err := p.open()
	if err != nil {
		return p, err
	}
	defer op.Close()
	dir, err := backupDir(op)
	if err != nil {
		return p, err
	}
	defer dir.Close()
	for i, e := range j.state.Entries {
		if e.Backup == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return p, err
		}
		name := fmt.Sprintf("%08d", i)
		if e.Backup != "backups/"+name {
			return p, fmt.Errorf("unexpected backup name in %q", j.dir)
		}
		info, err := os.Lstat(filepath.Join(j.dir, e.Backup))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return p, err
		}
		st := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || st.Nlink != 1 || st.Uid != uint32(os.Geteuid()) {
			return p, fmt.Errorf("unsafe backup %q", e.Backup)
		}
		if !info.ModTime().Before(before) {
			continue
		}
		p.files = append(p.files, payloadFile{name, info})
		p.Bytes += st.Blocks * 512
	}
	p.Files = len(p.files)
	return p, nil
}

func (p Payload) Remove(ctx context.Context) error {
	op, err := p.open()
	if err != nil {
		return err
	}
	defer op.Close()
	dir, err := backupDir(op)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, file := range p.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !samePayloadFile(dir, file.name, file.info) {
			return fmt.Errorf("journal: backup %q changed", file.name)
		}
		if err := unix.Unlinkat(int(dir.Fd()), file.name, 0); err != nil {
			return err
		}
	}
	return nil
}
