package filemeta

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSetTimesDoesNotFollowLastLink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(0, 123456789)
	if err := SetTimes(link, time.Unix(0, 0), stamp); err != nil {
		t.Fatal(err)
	}
	got, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ModTime().Equal(stamp) {
		t.Errorf("link mtime = %v", got.ModTime())
	}
	after, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("changed referent mtime")
	}
	missing := filepath.Join(dir, "missing")
	var pathErr *os.PathError
	if err := SetTimes(missing, stamp, stamp); !errors.Is(err, fs.ErrNotExist) || !errors.As(err, &pathErr) || pathErr.Path != missing {
		t.Fatalf("missing target error = %v", err)
	}
}
