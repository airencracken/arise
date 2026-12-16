package merge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A small incoming package on a system with many unrelated installed paths.
func BenchmarkCollisionPreflight(b *testing.B) {
	root, image, vdb := ownershipBenchmarkFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		collisions, err := checkCollisions(image, vdb, nil, root, make(directoryAliases))
		if err != nil || len(collisions) != 0 {
			b.Fatalf("collisions %v: %v", collisions, err)
		}
	}
}

func BenchmarkRemovalOwners(b *testing.B) {
	root, _, vdb := ownershipBenchmarkFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		owned, err := ownershipExcluding(root, vdb, []string{"/lib/file1"})
		if err != nil || owned["/usr/lib/file1"] {
			b.Fatal(err)
		}
	}
}

func ownershipBenchmarkFixture(b *testing.B) (string, string, string) {
	b.Helper()
	root, image := b.TempDir(), b.TempDir()
	vdb := filepath.Join(root, "var/db/pkg")
	for i := 0; i < 250; i++ {
		dir := filepath.Join(vdb, "cat", fmt.Sprintf("pkg%d-1", i))
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
		var records strings.Builder
		for j := 0; j < 400; j++ {
			fmt.Fprintf(&records, "obj /usr/share/pkg%d/file%d 0123456789abcdef0123456789abcdef 1\n", i, j)
		}
		if err := os.WriteFile(filepath.Join(dir, "CONTENTS"), []byte(records.String()), 0644); err != nil {
			b.Fatal(err)
		}
	}
	for _, dir := range []string{filepath.Join(root, "usr/lib"), filepath.Join(image, "lib")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			b.Fatal(err)
		}
	}
	if err := os.Symlink("usr/lib", filepath.Join(root, "lib")); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "lib/file1"), nil, 0644); err != nil {
		b.Fatal(err)
	}
	return root, image, vdb
}
