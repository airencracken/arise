package resolversnapshot

import (
	"encoding/gob"
	"errors"
	"os"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
)

func TestRoundTrip(t *testing.T) {
	directory := t.TempDir()
	db, err := ingest.OpenDB(directory)
	if err != nil {
		t.Fatal(err)
	}
	record := &metadata.PackageMetadata{
		Repository: "gentoo", RepositoryPath: "/repo", Category: "cat", Package: "pkg", Version: "1.2.3",
		SLOT: "0", KEYWORDS: "amd64", IUSE: "+ssl", RDEPEND: "dev-libs/foo", EAPI: "7", HOMEPAGE: "ssl? ( https://example.org )", SRC_URI: "https://example/pkg.tar", RESTRICT: "mirror strip", PROPERTIES: "interactive",
		EAPIDeprecated: true,
	}
	entries := make(chan *metadata.PackageMetadata, 1)
	entries <- record
	close(entries)
	if _, _, err := ingest.ReconcileWithProgress(db, entries, nil); err != nil {
		t.Fatal(err)
	}
	if err := Write(db, directory, 2); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := Read(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].HOMEPAGE != record.HOMEPAGE || got[0].CPV() != "cat/pkg-1.2.3" || got[0].RDEPEND != "dev-libs/foo" || got[0].RESTRICT != "mirror strip" || got[0].PROPERTIES != "interactive" || !got[0].EAPIDeprecated {
		t.Fatalf("snapshot = %+v", got)
	}
}

func TestSnapshotRecordCountAndZeroFields(t *testing.T) {
	directory := t.TempDir()
	for _, count := range []int{1, 2, 3} {
		f, err := os.Create(Path(directory))
		if err != nil {
			t.Fatal(err)
		}
		enc := gob.NewEncoder(f)
		for _, value := range []any{header{Magic: magic, Schema: schema, Count: count}, Record{Category: "cat", Package: "first", Version: "1", Rdepend: "cat/lib", EAPIBanned: true}, Record{Category: "cat", Package: "last", Version: "1"}} {
			if err := enc.Encode(value); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		rows, err := Read(directory)
		if count != 2 {
			if err == nil {
				t.Errorf("accepted count %d with two records", count)
			}
			continue
		}
		if err != nil || len(rows) != 2 || rows[1].RDEPEND != "" || rows[1].EAPIBanned {
			t.Fatalf("record fields leaked: %+v %v", rows, err)
		}
	}
}

func TestSnapshotRejectsMissingPropertiesSchema(t *testing.T) {
	dir := t.TempDir()
	file, err := os.Create(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := gob.NewEncoder(file).Encode(header{Magic: magic, Schema: 2}); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("pre-PROPERTIES snapshot was not invalidated: %v", err)
	}
}
