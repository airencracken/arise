package snapshotstore

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
)

// Badger truncates retired tables before unlinking them. Compaction in a
// candidate must not damage a reader's current index or its rollback copy.
func TestBadgerRetiringCandidateTablesPreservesPublishedData(t *testing.T) {
	logical := filepath.Join(t.TempDir(), "data")
	first, err := Prepare(logical)
	if err != nil {
		t.Fatal(err)
	}
	open := func(path string) *badger.DB {
		t.Helper()
		db, err := badger.Open(badger.DefaultOptions(path).WithLogger(nil))
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open(first.GenerationPath)
	if err := db.Update(func(tx *badger.Txn) error { return tx.Set([]byte("pkg:test"), []byte("record")) }); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.Publish(); err != nil {
		t.Fatal(err)
	}
	tables, err := filepath.Glob(filepath.Join(logical, "*.sst"))
	if err != nil || len(tables) == 0 {
		t.Fatalf("missing tables: %v", err)
	}
	second, err := Prepare(logical)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.SeedFromActive(); err != nil {
		t.Fatal(err)
	}
	db = open(second.GenerationPath)
	if err := db.DropAll(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range tables {
		if st, err := os.Stat(path); err != nil || st.Size() == 0 {
			t.Fatalf("published table truncated: %s (%v)", path, err)
		}
	}
	db = open(first.GenerationPath)
	defer db.Close()
	if err := db.View(func(tx *badger.Txn) error { _, err := tx.Get([]byte("pkg:test")); return err }); err != nil {
		t.Fatal(err)
	}
}
