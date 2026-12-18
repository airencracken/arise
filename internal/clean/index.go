package clean

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/durablefile"
)

type packageIndex struct {
	byPath   map[string]string
	raw      []byte
	files    map[string]os.FileInfo
	codecs   map[string]string
	original map[string][]byte
}

func readIndex(ctx context.Context, dir string) (*packageIndex, error) {
	index := &packageIndex{byPath: map[string]string{}, files: map[string]os.FileInfo{}, codecs: map[string]string{}, original: map[string][]byte{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if name != "Packages" && !strings.HasPrefix(name, "Packages.") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > 64<<20 {
			return nil, fmt.Errorf("unsafe package index %q", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		raw, codec, err := binpkg.DecodeIndex(ctx, name, data)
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
		return nil, nil
	}
	parsed, err := binpkg.ParsePackagesIndex(bytes.NewReader(index.raw))
	if err != nil {
		return nil, err
	}
	for _, e := range parsed.Packages {
		if index.byPath[e["PATH"]] != "" {
			return nil, fmt.Errorf("duplicate Packages path %q", e["PATH"])
		}
		index.byPath[e["PATH"]] = e["CPV"]
	}
	return index, nil
}

// Preserve unknown fields, explicit empty values and inherited defaults.
func (index *packageIndex) filter(remove map[string]bool, now time.Time) ([]byte, error) {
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
	if _, err := binpkg.ParsePackagesIndex(bytes.NewReader(out.Bytes())); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Publish metadata first. Interruption can leave an unlisted file, never
// a newly dangling index entry. Restore earlier variants on publication failure.
func (index *packageIndex) publish(ctx context.Context, tree *os.Root, dir string, items []candidate, now time.Time) error {
	current, err := readIndex(ctx, dir)
	if err != nil {
		return err
	}
	if current == nil && index == nil {
		return nil
	}
	if current == nil || index == nil || len(current.files) != len(index.files) {
		return fmt.Errorf("Packages changed during cleanup")
	}
	for name, old := range index.files {
		if info := current.files[name]; info == nil || !unchanged(old, info) {
			return fmt.Errorf("%s changed during cleanup", name)
		}
	}
	remove := map[string]bool{}
	for _, item := range items {
		rel, err := filepath.Rel(dir, item.item.Path)
		if err != nil {
			return err
		}
		if index.byPath[rel] != "" {
			remove[rel] = true
		}
	}
	if len(remove) == 0 {
		return nil
	}
	plain, err := index.filter(remove, now)
	if err != nil {
		return err
	}
	var names []string
	prepared := map[string][]byte{}
	for name, codec := range index.codecs {
		encoded, err := binpkg.EncodeIndex(ctx, codec, plain)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		check, _, err := binpkg.DecodeIndex(ctx, name, encoded)
		if err != nil || !bytes.Equal(check, plain) {
			return fmt.Errorf("failed to verify encoded %s", name)
		}
		names = append(names, name)
		prepared[name] = encoded
	}
	slices.Sort(names)
	write := func(name string, data []byte) error {
		tmp := ".clean-" + rand.Text()
		f, err := tree.OpenFile(tmp, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
		defer tree.Remove(tmp)
		old := index.files[name]
		st := old.Sys().(*syscall.Stat_t)
		if err := f.Chown(int(st.Uid), int(st.Gid)); err != nil {
			f.Close()
			return err
		}
		if err := durablefile.Finish(f, data, old.Mode().Perm()); err != nil {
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
