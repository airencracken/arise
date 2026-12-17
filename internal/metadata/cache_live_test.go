//go:build live_portage

package metadata

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/gentooling"
)

// Compare both readers to the on-disk name/digest pairs independently.
// A tree can contain only modern entries, so also exercise the same records
// with a shorter legacy list in both key orders without writing to the tree.
func TestLiveCacheInheritance(t *testing.T) {
	root := os.Getenv("PORTAGE_REPO")
	if root == "" {
		root = "/var/db/repos/gentoo"
	}
	root, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "metadata/md5-cache")
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("expected cache records in %s: %v", dir, err)
	}
	repos := []gentooling.Repository{{Name: "gentoo", Location: root}}
	got, err := gentooling.ReadRepositoryCandidates(t.Context(), repos, gentooling.CandidateOptions{Integrity: gentooling.RequireComplete})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != len(paths) {
		t.Fatalf("read %d of %d records", len(got.Candidates), len(paths))
	}
	pending := make(map[string]bool, len(paths))
	for _, path := range paths {
		pending[path] = true
	}
	digests := NewEclassDigests(filepath.Join(root, "eclass"))
	multiple := 0
	for _, candidate := range got.Candidates {
		path := candidate.MetadataPath
		if !pending[path] {
			t.Fatalf("unexpected or repeated cache entry %s", path)
		}
		delete(pending, path)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fields, err := ParseMD5Dict(string(raw))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if err := digests.Verify(fields); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var names []string
		for index, field := range strings.Split(fields["_eclasses_"], "\t") {
			if index%2 == 0 && field != "" {
				names = append(names, field)
			}
		}
		if !slices.Equal(candidate.Inherited, names) {
			t.Fatalf("%s: candidate inherited %q, want %q", path, candidate.Inherited, names)
		}
		cpv, err := filepath.Rel(dir, path)
		if err != nil {
			t.Fatal(err)
		}
		check := func(data []byte) {
			t.Helper()
			m, err := ParseCacheEntry(cpv, data)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if !slices.Equal(strings.Fields(m.INHERITED), names) {
				t.Fatalf("%s: cache inherited %q, want %q", path, m.INHERITED, names)
			}
		}
		check(raw)
		if len(names) > 1 {
			multiple++
			legacy := "INHERITED=" + names[0] + "\n"
			pairs := "_eclasses_=" + fields["_eclasses_"] + "\n"
			header := "EAPI=" + candidate.EAPI + "\n"
			check([]byte(header + legacy + pairs))
			check([]byte(header + pairs + legacy))
		}
	}
	if multiple == 0 {
		t.Fatal("no multi-eclass cache entries to test")
	}
	t.Logf("checked %d records, %d multi-eclass entries in both key orders", len(paths), multiple)
}
