package snapshotstore

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ShareClosedFiles is only for a completed, closed candidate immediately
// before publication. Published generations are immutable. SeedFromActive
// and private Badger readers must still copy all writable files before opening.
// Failure to share an individual file leaves the independent copy intact.
func (c *Candidate) ShareClosedFiles() int64 {
	source, err := filepath.EvalSymlinks(c.LogicalPath)
	if err != nil || !strings.HasPrefix(filepath.Base(source), "gen-") {
		return 0
	}
	root, err := filepath.EvalSymlinks(c.generationRoot)
	if err != nil || filepath.Dir(source) != root {
		return 0
	}
	entries, err := os.ReadDir(c.GenerationPath)
	if err != nil {
		return 0
	}
	var shared int64
	a, b := make([]byte, 128<<10), make([]byte, 128<<10)
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if !entry.Type().IsRegular() || ext != ".vlog" && ext != ".sst" {
			continue
		}
		shared += shareFile(filepath.Join(source, entry.Name()), filepath.Join(c.GenerationPath, entry.Name()), a, b)
	}
	return shared
}

func shareFile(src, dst string, a, b []byte) int64 {
	from, err := os.Lstat(src)
	if err != nil || !from.Mode().IsRegular() {
		return 0
	}
	to, err := os.Lstat(dst)
	if err != nil || from.Mode() != to.Mode() || from.Size() != to.Size() || os.SameFile(from, to) {
		return 0
	}
	old, cur := from.Sys().(*syscall.Stat_t), to.Sys().(*syscall.Stat_t)
	if old.Uid != cur.Uid || old.Gid != cur.Gid {
		return 0
	}
	// Link first, so rotation of the active generation cannot swap in an
	// unchecked file between comparison and rename.
	tmp := dst + ".share"
	if os.Link(src, tmp) != nil {
		return 0
	}
	defer os.Remove(tmp)
	linked, err := os.Lstat(tmp)
	if err != nil || !os.SameFile(from, linked) {
		return 0
	}
	in, err := os.Open(tmp)
	if err != nil {
		return 0
	}
	defer in.Close()
	out, err := os.Open(dst)
	if err != nil {
		return 0
	}
	defer out.Close()
	for left := to.Size(); left > 0; {
		n := min(int64(len(a)), left)
		if _, err := io.ReadFull(in, a[:n]); err != nil {
			return 0
		}
		if _, err := io.ReadFull(out, b[:n]); err != nil || !bytes.Equal(a[:n], b[:n]) {
			return 0
		}
		left -= n
	}
	if os.Rename(tmp, dst) != nil {
		return 0
	}
	return cur.Blocks * 512
}
