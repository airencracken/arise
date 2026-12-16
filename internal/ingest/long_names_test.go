package ingest

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/dgraph-io/badger/v4"
)

// Exercise the index itself. An atom parser can accept a name that exceeds
// the storage engine's key limit, including in a secondary index alone.
func TestPMSIndexLengths(t *testing.T) {
	long := strings.Repeat("x", 1<<16)
	version := "1" + strings.Repeat(".0", 1<<15)
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, field := range []string{"name", "version", "repository", "slot", "keyword", "license", "combined"} {
				t.Run(field, func(t *testing.T) {
					db := openTestDB(t)
					a := &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", Repository: "repo", EAPI: api, SLOT: "0", KEYWORDS: "amd64", LICENSE: "MIT"}
					b := *a
					b.Version = "2"
					switch field {
					case "name":
						a.Package, b.Package = long+"a", long+"b"
					case "version":
						a.Version, b.Version = version+"1", version+"2"
					case "repository":
						a.Repository, b.Repository = long+"a", long+"b"
					case "slot":
						a.SLOT, b.SLOT = long+"a", long+"b"
					case "keyword":
						a.KEYWORDS, b.KEYWORDS = long+"a", long+"b"
					case "license":
						a.LICENSE, b.LICENSE = long+"a", long+"b"
					case "combined":
						a.Repository, b.Repository = long[:33000]+"a", long[:33000]+"b"
					}
					for i := 0; i < 2; i++ {
						stats, seen, err := ReconcileWithProgress(db, sendEntries(t, a, &b), nil)
						if err != nil || stats.Changed != 2-2*i || stats.Unchanged != 2*i || len(seen) != 2 {
							t.Fatalf("pass %d %+v: %.240v", i, stats, err)
						}
						if removed, err := RemoveMissing(db, seen); err != nil || removed != 0 {
							t.Fatalf("removed %d active records: %v", removed, err)
						}
					}
					checkLongLookups(t, db, a, &b)
					old := a.SLOT
					a.SLOT = long + "c"
					stats, seen, err := ReconcileWithProgress(db, sendEntries(t, a), nil)
					if err != nil || stats.Changed != 1 {
						t.Fatalf("refresh %+v: %v", stats, err)
					}
					if removed, err := RemoveMissing(db, seen); err != nil || removed != 1 {
						t.Fatalf("removed %d stale records: %v", removed, err)
					}
					for slot, want := range map[string]int{old: 0, a.SLOT: 1} {
						if rows, err := QuerySlot(db, slot); err != nil || len(rows) != want {
							t.Errorf("refreshed SLOT: got %d want %d: %v", len(rows), want, err)
						}
					}
				})
			}
		})
	}
}

func checkLongLookups(t *testing.T, db *badger.DB, a, b *metadata.PackageMetadata) {
	t.Helper()
	for _, tc := range []struct {
		query      func(*badger.DB, string) ([]*metadata.PackageMetadata, error)
		key, other string
	}{
		{QueryVersions, a.Key(), b.Key()}, {QueryRepository, a.Repository, b.Repository},
		{QuerySlot, a.SLOT, b.SLOT}, {QueryKeyword, a.KEYWORDS, b.KEYWORDS}, {QueryLicense, a.LICENSE, b.LICENSE},
	} {
		want := 1
		if tc.key == tc.other {
			want++
		}
		got, err := tc.query(db, tc.key)
		if err != nil || len(got) != want || !slices.ContainsFunc(got, func(m *metadata.PackageMetadata) bool { return reflect.DeepEqual(m, a) }) {
			t.Errorf("lookup key length %d: got %d want %d: %v", len(tc.key), len(got), want, err)
		}
	}
	var all []string
	if err := QueryKeys(db, "pkg:", func(cp string) error { all = append(all, cp); return nil }); err != nil {
		t.Fatal(err)
	}
	slices.Sort(all)
	if !slices.Equal(all, slices.Compact([]string{a.Key(), b.Key()})) {
		t.Errorf("full listing lost or duplicated names, got %d entries", len(all))
	}
	var keys []string
	err := QueryKeys(db, "pkg:"+a.Key(), func(cp string) error { keys = append(keys, cp); return nil })
	if err != nil || len(keys) != 1 || keys[0] != a.Key() {
		t.Errorf("prefix listed %d names: %v", len(keys), err)
	}
	for _, workers := range []int{1, 2} {
		n := 0
		err := QueryRangeParallel(db, "pkg:"+a.RepositoryCPVKey(), workers, func(m *metadata.PackageMetadata) error { n++; return nil })
		if err != nil || n != 1 {
			t.Errorf("prefix with %d workers got %d records: %v", workers, n, err)
		}
	}
}
