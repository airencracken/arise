package clean

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/worklease"
)

func capturedFile(t *testing.T, o Options, age time.Duration) *journal.Journal {
	t.Helper()
	file := filepath.Join(o.Root, "payload")
	put(t, file, "original contents")
	j, err := journal.Begin(o.Journal, o.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err = j.Capture(file); err != nil {
		t.Fatal(err)
	}
	if age < 0 {
		return j
	}
	if err = j.Commit(); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-age)
	for _, name := range []string{"state.json", "backups/00000000"} {
		if err = os.Chtimes(filepath.Join(j.Dir(), name), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	return j
}

func TestJournalRetention(t *testing.T) {
	o := fixture(t)
	o.Target, o.Age, o.Keep = "journals", 7*24*time.Hour, 2
	old := capturedFile(t, o, 300*time.Hour)
	second := capturedFile(t, o, 200*time.Hour)
	recent := capturedFile(t, o, time.Hour)
	pinned := capturedFile(t, o, 400*time.Hour)
	put(t, pinned.Dir()+"/.keep", "")
	another := o
	another.Root = t.TempDir()
	foreign := capturedFile(t, another, 500*time.Hour)
	rolled := capturedFile(t, o, -1)
	if err := rolled.Rollback(); err != nil {
		t.Fatal(err)
	}
	payload := old.Dir() + "/backups/00000000"
	put(t, old.Dir()+"/backups/unrelated", "retain")
	state, err := os.ReadFile(old.Dir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		o.Apply = apply
		r, err := Run(t.Context(), o, time.Now())
		if err != nil || r.Preview == apply || len(r.Sections) != 1 || len(r.Sections[0].Items) != 1 || r.Sections[0].Items[0].Path != old.Dir()+"/backups" {
			t.Fatalf("%+v %v", r, err)
		}
		if _, err := os.Stat(payload); os.IsNotExist(err) != apply {
			t.Fatalf("apply=%v %v", apply, err)
		}
	}
	for _, j := range []*journal.Journal{second, recent, pinned, foreign, rolled} {
		if _, err := os.Stat(j.Dir() + "/backups/00000000"); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(old.Dir() + "/state.json"); err != nil || string(got) != string(state) {
		t.Fatal("changed history", err)
	}
	if _, err := os.Stat(old.Dir() + "/backups/unrelated"); err != nil {
		t.Fatal(err)
	}
	if j, err := journal.Open(old.Dir()); err != nil || j.Status() != "committed" || j.Summary().Entries != 1 {
		t.Fatal(err)
	}
	if r, err := Run(t.Context(), o, time.Now()); err != nil || len(r.Sections[0].Items) != 0 {
		t.Fatal("not idempotent", r, err)
	}
}

func TestJournalCleanupFailsClosed(t *testing.T) {
	for _, risk := range []string{"active", "malformed", "linked", "redirected", "resume", "shared parent"} {
		t.Run(risk, func(t *testing.T) {
			o := fixture(t)
			o.Target, o.Apply = "journals", true
			old := capturedFile(t, o, 300*time.Hour)
			bad := capturedFile(t, o, 200*time.Hour)
			switch risk {
			case "active":
				capturedFile(t, o, -1)
			case "malformed":
				put(t, bad.Dir()+"/state.json", "{")
			case "linked":
				if err := os.Link(bad.Dir()+"/backups/00000000", o.Root+"/link"); err != nil {
					t.Fatal(err)
				}
			case "redirected":
				if err := os.Rename(bad.Dir()+"/backups", o.Root+"/outside"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(o.Root+"/outside", bad.Dir()+"/backups"); err != nil {
					t.Fatal(err)
				}
			case "resume":
				put(t, o.Resume, "pending")
			case "shared parent":
				if err := os.Chmod(o.Journal, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Run(t.Context(), o, time.Now()); err == nil {
				t.Fatal("accepted", risk)
			}
			for _, j := range []*journal.Journal{old, bad} {
				if _, err := os.Stat(j.Dir() + "/backups/00000000"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestRetainedBuildNeedsItsOwnTarget(t *testing.T) {
	o := fixture(t)
	dir, err := os.MkdirTemp(o.Workdir, "app-test-broken-1-")
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir+"/log", "evidence")
	l, err := worklease.Track(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.RetainFailed(); err != nil {
		t.Fatal(err)
	}
	o.Apply = true
	for _, target := range []string{"builds", "all", "failed-builds"} {
		o.Target = target
		now := time.Now()
		if target != "failed-builds" {
			now = now.Add(48 * time.Hour)
		}
		if _, err := Run(t.Context(), o, now); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir + "/log"); err != nil {
			t.Fatal("lost retained work", target, err)
		}
	}
	for _, apply := range []bool{false, true} {
		o.Apply = apply
		r, err := Run(t.Context(), o, time.Now().Add(48*time.Hour))
		if err != nil || len(r.Sections[0].Items) != 1 {
			t.Fatal(r, err)
		}
		if _, err := os.Stat(dir); os.IsNotExist(err) != apply {
			t.Fatal(dir, err)
		}
	}
}
