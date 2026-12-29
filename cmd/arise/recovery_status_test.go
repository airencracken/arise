package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/journal"
)

func TestRecoveryStatusExplainsEvidenceAndPrioritizesActive(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	db := filepath.Join(root, "prefix/var/db/pkg")
	active, err := journal.Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := active.Capture(filepath.Join(root, "etc/conf\nunsafe")); err != nil {
		t.Fatal(err)
	}
	updated := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(active.Dir(), "entries.jsonl"), updated, updated); err != nil {
		t.Fatal(err)
	}
	done, err := journal.Begin(base, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"cat/demo-1/SLOT", "cat/demo-1/CONTENTS", "cat/demo-2", "cat/invalid/foo"} {
		if err := done.Capture(filepath.Join(db, path)); err != nil {
			t.Fatal(err)
		}
	}
	if err := done.Commit(); err != nil {
		t.Fatal(err)
	}
	newer := updated.Add(time.Hour)
	if err := os.Chtimes(filepath.Join(done.Dir(), "state.json"), newer, newer); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := writeRecoveryStatus(&out, base, db, false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"1 active journal", "arise --pretend recover rollback " + active.Summary().ID, "cat/demo-1, cat/demo-2", "4 recorded paths", "Completed", updated.Format("2006-01-02 15:04 MST"), `etc/conf\nunsafe`} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if strings.Index(text, active.Summary().ID) > strings.Index(text, done.Summary().ID) || strings.Contains(text, "cat/invalid") || strings.Contains(text, "conf\nunsafe") || strings.Contains(text, "rollback "+done.Summary().ID) {
		t.Fatal(text)
	}
	out.Reset()
	if err := writeRecoveryStatus(&out, base, db, true); err != nil || !strings.Contains(out.String(), "cat/demo-1/CONTENTS") {
		t.Fatal(err, out.String())
	}
	if err := os.Mkdir(filepath.Join(base, "zz-corrupt"), 0700); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := writeRecoveryStatus(&out, base, db, false); err == nil || out.Len() != 0 {
		t.Fatalf("misleading partial output %q, err %v", out.String(), err)
	}
}

func TestRecoveryStatusLimitsOnlyFinishedHistory(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	db := filepath.Join(root, "var/db/pkg")
	var ids []string
	for i := range 10 {
		j, err := journal.Begin(base, root)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.Summary().ID)
		if i < 4 {
			continue
		}
		if i%2 == 0 {
			err = j.Commit()
		} else {
			err = j.Rollback()
		}
		if err != nil {
			t.Fatal(err)
		}
		when := time.Unix(1700000000+int64(i), 0)
		if err := os.Chtimes(filepath.Join(j.Dir(), "state.json"), when, when); err != nil {
			t.Fatal(err)
		}
	}

	for _, verbose := range []bool{false, true} {
		var out strings.Builder
		if err := writeRecoveryStatus(&out, base, db, verbose); err != nil {
			t.Fatal(err)
		}
		text := out.String()
		for i, id := range ids {
			if strings.Contains(text, "|  "+id+"\n") != (verbose || i < 4 || i >= 7) {
				t.Fatalf("unexpected history for %s, verbose=%t:\n%s", id, verbose, text)
			}
			if strings.Contains(text, "arise --pretend recover rollback "+id+"\n") != (i < 4) {
				t.Fatalf("incorrect preview for %s:\n%s", id, text)
			}
		}
		if strings.Contains(text, "3 older journals") == verbose {
			t.Fatalf("incorrect summary: %s", text)
		}
	}
}
