package binpkg

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/durablefile"
)

// IndexSet is a snapshot of Packages and its compressed variants. Callers
// hold the package directory locks across validation and publication.
type IndexSet struct {
	Parsed   *PackagesIndex
	byPath   map[string]string
	raw      []byte
	files    map[string]os.FileInfo
	handles  map[string]*os.File
	codecs   map[string]string
	original map[string][]byte
}

// Close releases the inodes pinned while the caller inspected the archives.
func (index *IndexSet) Close() {
	for _, f := range index.handles {
		f.Close()
	}
	index.handles = nil
}

// ReadIndexSet also handles a directory with only compressed indexes.
// The caller must Close the snapshot when done.
func ReadIndexSet(ctx context.Context, dir string) (_ *IndexSet, err error) {
	index := &IndexSet{
		byPath: map[string]string{}, files: map[string]os.FileInfo{},
		handles: map[string]*os.File{}, codecs: map[string]string{}, original: map[string][]byte{},
	}
	defer func() {
		if err != nil {
			index.Close()
		}
	}()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "Packages" && !strings.HasPrefix(name, "Packages.") {
			continue
		}
		// An unlink followed by a create can recycle both the inode and
		// timestamps in one clock tick. Pin the original until publication.
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, err
		}
		index.handles[name] = f
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > maxPackagesIndexBytes {
			return nil, fmt.Errorf("unsafe package index %q", name)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxPackagesIndexBytes+1))
		if err != nil {
			return nil, err
		}
		raw, codec, err := DecodeIndex(ctx, name, data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if len(index.files) > 0 && !bytes.Equal(raw, index.raw) {
			return nil, fmt.Errorf("inconsistent index %s", name)
		}
		index.raw = raw
		index.files[name] = info
		index.codecs[name] = codec
		index.original[name] = data
	}
	if len(index.files) == 0 {
		index.Parsed = &PackagesIndex{Header: map[string]string{"VERSION": "0"}}
		return index, nil
	}
	parsed, err := ParsePackagesIndex(bytes.NewReader(index.raw))
	if err != nil {
		return nil, err
	}
	index.Parsed = parsed
	for _, e := range parsed.Packages {
		if index.byPath[e["PATH"]] != "" {
			return nil, fmt.Errorf("duplicate Packages path %q", e["PATH"])
		}
		index.byPath[e["PATH"]] = e["CPV"]
	}
	return index, nil
}

// CPV returns the indexed package for a relative archive path.
func (index *IndexSet) CPV(path string) string { return index.byPath[path] }

// Remove rewrites only existing variants and preserves unknown record fields.
// Even an unlisted archive must not be deleted on a stale snapshot.
func (index *IndexSet) Remove(ctx context.Context, tree *os.Root, paths []string, now time.Time) error {
	remove := map[string]bool{}
	for _, path := range paths {
		if index.byPath[path] != "" {
			remove[path] = true
		}
	}
	if len(remove) == 0 {
		return index.check(tree)
	}
	plain, err := index.filter(remove, now)
	if err != nil {
		return err
	}
	return index.publish(ctx, tree, plain, false)
}

// Append adds a built package and ensures that a canonical Packages file
// exists, even when the initial directory only had compressed variants.
func (index *IndexSet) Append(ctx context.Context, tree *os.Root, entry PackageIndexEntry, now time.Time) error {
	if index.byPath[entry["PATH"]] != "" {
		return fmt.Errorf("duplicate Packages path %q", entry["PATH"])
	}
	next := *index.Parsed
	next.Packages = append(slices.Clone(next.Packages), entry)
	plain, err := next.Encode(now)
	if err != nil {
		return err
	}
	return index.publish(ctx, tree, plain, true)
}

// Preserve unknown fields, explicit empty values and inherited defaults.
func (index *IndexSet) filter(remove map[string]bool, now time.Time) ([]byte, error) {
	var out bytes.Buffer
	records := bytes.Split(bytes.TrimRight(index.raw, "\n"), []byte("\n\n"))
	if len(records) != len(index.byPath)+1 {
		return nil, fmt.Errorf("unsupported Packages record boundaries")
	}
	fmt.Fprintf(&out, "PACKAGES: %d\nTIMESTAMP: %d\n", len(index.byPath)-len(remove), now.Unix())
	for _, line := range strings.Split(string(records[0]), "\n") {
		if !strings.HasPrefix(line, "PACKAGES:") && !strings.HasPrefix(line, "TIMESTAMP:") {
			fmt.Fprintln(&out, line)
		}
	}
	out.WriteByte('\n')
	for _, record := range records[1:] {
		path := ""
		for line := range strings.SplitSeq(string(record), "\n") {
			if v, ok := strings.CutPrefix(line, "PATH:"); ok {
				path = strings.TrimPrefix(v, " ")
			}
		}
		if index.byPath[path] == "" {
			return nil, fmt.Errorf("unrecognized Packages record")
		}
		if !remove[path] {
			out.Write(record)
			out.WriteString("\n\n")
		}
	}
	if _, err := ParsePackagesIndex(bytes.NewReader(out.Bytes())); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (index *IndexSet) check(tree *os.Root) error {
	if index.handles == nil {
		return fmt.Errorf("closed Packages snapshot")
	}
	entries, err := fs.ReadDir(tree.FS(), ".")
	if err != nil {
		return err
	}
	found := 0
	for _, entry := range entries {
		name := entry.Name()
		if name != "Packages" && !strings.HasPrefix(name, "Packages.") {
			continue
		}
		found++
		old := index.files[name]
		info, err := tree.Lstat(name)
		if err != nil {
			return err
		}
		if old == nil || !os.SameFile(old, info) || old.Mode() != info.Mode() ||
			old.Size() != info.Size() || !old.ModTime().Equal(info.ModTime()) ||
			old.Sys().(*syscall.Stat_t).Ctim != info.Sys().(*syscall.Stat_t).Ctim {
			return fmt.Errorf("%s changed during index update", name)
		}
		// In-place changes can also fall within one timestamp tick.
		want := index.original[name]
		var buf [32768]byte
		for offset := 0; offset < len(want); {
			block := buf[:min(len(want)-offset, len(buf))]
			if _, err := index.handles[name].ReadAt(block, int64(offset)); err != nil {
				return err
			}
			if !bytes.Equal(block, want[offset:offset+len(block)]) {
				return fmt.Errorf("%s content changed during index update", name)
			}
			offset += len(block)
		}
	}
	if found != len(index.files) {
		return fmt.Errorf("Packages changed during index update")
	}
	return nil
}

// Verify every encoded variant before changing any files. Restore earlier
// variants if a later rename fails or the operation is cancelled.
func (index *IndexSet) publish(ctx context.Context, tree *os.Root, plain []byte, ensurePlain bool) error {
	var names []string
	prepared := map[string][]byte{}
	for name, codec := range index.codecs {
		encoded, err := EncodeIndex(ctx, codec, plain)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		check, _, err := DecodeIndex(ctx, name, encoded)
		if err != nil || !bytes.Equal(check, plain) {
			return fmt.Errorf("failed to verify encoded %s", name)
		}
		names = append(names, name)
		prepared[name] = encoded
	}
	slices.Sort(names)
	if ensurePlain && index.files["Packages"] == nil {
		// Create the new file last so rollback only ever replaces existing files.
		names = append(names, "Packages")
		prepared["Packages"] = plain
	}
	if err := index.check(tree); err != nil {
		return err
	}
	write := func(name string, data []byte) error {
		tmp := ".index-" + rand.Text()
		f, err := tree.OpenFile(tmp, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		defer tree.Remove(tmp)
		mode := os.FileMode(0644)
		old := index.files[name]
		if old == nil && len(index.files) > 0 {
			// A new canonical index must not expose a private binhost.
			mode = 0600
		}
		if old != nil {
			mode = old.Mode().Perm()
			st := old.Sys().(*syscall.Stat_t)
			if err := f.Chown(int(st.Uid), int(st.Gid)); err != nil {
				f.Close()
				return err
			}
		}
		if err := durablefile.Finish(f, data, mode); err != nil {
			return err
		}
		return tree.Rename(tmp, name)
	}
	for i, name := range names {
		err := ctx.Err()
		if err == nil {
			err = write(name, prepared[name])
		}
		if err != nil {
			for _, old := range names[:i] {
				err = errors.Join(err, write(old, index.original[old]))
			}
			return err
		}
	}
	parent, err := tree.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
