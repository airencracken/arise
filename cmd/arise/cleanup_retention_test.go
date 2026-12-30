package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func sharedCleanupFixture(t *testing.T) string {
	t.Helper()
	db := cleanupFixture(t)
	for k, v := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "CONTENTS": "", "BUILD_TIME": "100", "RDEPEND": "cat/old"} {
		healthWrite(t, filepath.Join(db, "cat/second-1", k), v+"\n")
	}
	return db
}

func TestCleanupKeep(t *testing.T) {
	sharedCleanupFixture(t)
	review := func(args ...string) cleanupPlan {
		t.Helper()
		p, _, _, err := reviewCleanup(t.Context(), args)
		if err != nil || p.Blocker != "" {
			t.Fatal(err, p.Blocker)
		}
		return p
	}
	base := review()
	if len(base.Results) != 3 || !base.Complete {
		t.Fatal(base)
	}
	for _, cpv := range []string{"=cat/client-1", "=cat/second-1"} {
		p := review("--keep", cpv)
		if !p.Complete || len(p.Results) != 1 || slices.Contains(p.Targets, cpv) || slices.Contains(p.Targets, "=cat/old-1") || p.PlanSHA256 == base.PlanSHA256 || !slices.Equal(p.Keep, []string{cpv}) {
			t.Fatal(p)
		}
	}
	both := review("--keep", "=cat/second-1", "--keep", "=cat/client-1")
	if len(both.Results) != 0 || both.Complete || both.PlanSHA256 != "" {
		t.Fatal(both)
	}
	for _, args := range [][]string{{"--keep"}, {"--keep", "cat/client"}, {"--keep", "=cat/missing-2"}, {"--keep", "=cat/client-1", "--keep", "=cat/client-1"}, {"cat/client", "--keep", "=cat/old-1"}, {"--keep", "=cat/client-1", "--after-deselect", "cat/new"}} {
		if _, _, _, err := reviewCleanup(t.Context(), args); err == nil {
			t.Fatal("accepted unsafe scope", args)
		}
	}
	world, err := os.ReadFile(*worldFile)
	if err != nil || string(world) != "cat/new\n" {
		t.Fatal("world changed", err)
	}
}
