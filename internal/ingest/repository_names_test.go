package ingest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestRepositoryNames(t *testing.T) {
	db := openTestDB(t)
	long := strings.Repeat("x", 65536)
	record := func(repo, pkg, version string) *metadata.PackageMetadata {
		return &metadata.PackageMetadata{Repository: repo, Category: "cat", Package: pkg, Version: version, SLOT: "0", EAPI: "8"}
	}
	_, err := Ingest(db, sendEntries(t, record("test", "tool", "1"), record("test", "tool", "2"), record("test", "alpha", "1"), record("tester", "other", "1"), record("test", long, "1"), record(long+"x", "one", "1"), record(long+"y", "two", "1")))
	if err != nil {
		t.Fatal(err)
	}
	for repo, want := range map[string][]string{"test": {"cat/alpha", "cat/tool", "cat/" + long}, long + "y": {"cat/two"}, "absent": nil} {
		got, err := RepositoryNames(t.Context(), db, repo)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%.20s got %d names, want %d: %v", repo, len(got), len(want), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := RepositoryNames(ctx, db, "test"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
