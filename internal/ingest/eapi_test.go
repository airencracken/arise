package ingest

import (
	"bytes"
	"encoding/gob"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/dgraph-io/badger/v4"
)

// The storage layer must still be able to invalidate an old entry, but a
// lookup or filter must never consume the metadata of an unknown dialect.
func TestPMSIndexEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"exact", "versions", "scan", "secondary", "legacy", "replace"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				db := openTestDB(t)
				record := func(v, level string) *metadata.PackageMetadata {
					return &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: v, EAPI: level, Repository: "repo", SLOT: "0", LICENSE: "MIT", KEYWORDS: "amd64", IUSE: "ssl"}
				}
				known := record("1", api)
				future := record("2", "10")
				bad := record("3", "0"+api)
				reserved := record("4", "paludis-test")
				load := func(rows ...*metadata.PackageMetadata) {
					t.Helper()
					if _, err := Ingest(db, sendEntries(t, rows...)); err != nil {
						t.Fatal(err)
					}
				}
				assertKnown := func(rows []*metadata.PackageMetadata, err error) {
					t.Helper()
					if err != nil || len(rows) != 1 || rows[0].Version != "1" || rows[0].EAPI != api {
						t.Errorf("wanted recognized version 1 only, got %d rows, %v", len(rows), err)
					}
				}
				if mode != "legacy" && mode != "replace" {
					load(known, future, bad, reserved)
				}
				switch mode {
				case "exact":
					calls := 0
					m, err := QueryMatching(db, "cat/tool", func(row *metadata.PackageMetadata) bool { calls++; return true })
					if err != nil || m == nil || m.Version != "1" || calls != 1 {
						t.Errorf("query exposed unsupported versions, calls=%d, error=%v", calls, err)
					}
				case "versions":
					assertKnown(QueryVersions(db, "cat/tool"))
				case "scan":
					for _, workers := range []int{1, 3} {
						var rows []*metadata.PackageMetadata
						err := QueryRangeParallel(db, "pkg:", workers, func(m *metadata.PackageMetadata) error { rows = append(rows, m); return nil })
						assertKnown(rows, err)
					}
				case "secondary":
					assertKnown(QueryRepository(db, "repo"))
					assertKnown(QuerySlot(db, "0"))
					assertKnown(QueryLicense(db, "MIT"))
					assertKnown(QueryKeyword(db, "amd64"))
					if rows, err := QueryEAPI(db, "10"); err != nil || len(rows) != 0 {
						t.Errorf("future EAPI in lookup: %v %v", rows, err)
					}
				case "legacy":
					for _, m := range []*metadata.PackageMetadata{bad, known} {
						var buf bytes.Buffer
						if err := gob.NewEncoder(&buf).Encode(m); err != nil {
							t.Fatal(err)
						}
						if err := db.Update(func(tx *badger.Txn) error { return tx.Set(encodeKey("cat/tool"), buf.Bytes()) }); err != nil {
							t.Fatal(err)
						}
						if m == known {
							load(future)
						}
						rows, err := QueryVersions(db, "cat/tool")
						if err != nil || len(rows) != 0 {
							t.Errorf("revived stale schema-1 metadata: %v %v", rows, err)
						}
						if got, err := Query(db, "cat/tool"); err != nil || got != nil {
							t.Errorf("legacy query exposed %v %v", got, err)
						}
					}
				case "replace":
					for _, level := range []string{api, "10", api} {
						entry := record("1", level)
						if _, _, err := ReconcileWithProgress(db, sendEntries(t, entry), nil); err != nil {
							t.Fatal(err)
						}
						rows, err := QueryRepository(db, "repo")
						if level == api {
							assertKnown(rows, err)
						} else if err != nil || len(rows) != 0 {
							t.Error("stale secondary hit after EAPI change")
						}
					}
				}
			})
		}
	}
}
