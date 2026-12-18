package binpkg

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIndexSetRejectsConcurrentChange(t *testing.T) {
	for _, change := range []string{"added", "removed", "replaced", "in-place"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			tree, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer tree.Close()
			path := filepath.Join(dir, "Packages")
			plain := []byte("PACKAGES: 1\n\nCPV: app-test/demo-1\nPATH: app-test/demo-1.tbz2\n\n")
			if err := os.WriteFile(path, plain, 0644); err != nil {
				t.Fatal(err)
			}
			compressed, err := EncodeIndex(t.Context(), "gzip", plain)
			if err != nil {
				t.Fatal(err)
			}
			if change != "added" {
				if err := os.WriteFile(path+".gz", compressed, 0644); err != nil {
					t.Fatal(err)
				}
			}
			set, err := ReadIndexSet(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer set.Close()
			if change == "in-place" {
				compressed[len(compressed)-1] ^= 1
			} else if change != "added" {
				if err := os.Remove(path + ".gz"); err != nil {
					t.Fatal(err)
				}
			}
			if change != "removed" {
				if err := os.WriteFile(path+".gz", compressed, 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := set.Remove(t.Context(), tree, []string{"app-test/demo-1.tbz2"}, time.Now()); err == nil {
				t.Fatal("stale snapshot accepted")
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, plain) {
				t.Fatalf("changed canonical index %q, %v", got, err)
			}
		})
	}
}
