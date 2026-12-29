//go:build tui

package dispatchconf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func testSelection(t *testing.T) *Selection {
	t.Helper()
	root, opts := fixtureOptions(t)
	writeFixture(t, filepath.Join(root, "etc/service"), "port=7\n# debug=no\n", 0600)
	writeFixture(t, filepath.Join(root, "etc/._cfg0001_service"), "port=8\ndebug=yes\nremoved=yes\na=1\nb=2\n", 0600)
	writeFixture(t, filepath.Join(opts.ArchiveDir, "etc/service.dist"), "removed=no\n", 0600)
	found, err := Discover(opts)
	if err != nil || len(found) != 1 {
		t.Fatalf("discover %v %v", found, err)
	}
	s, err := ReviewOptions(opts, found[0])
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSelectionPreservesLocalAndArchives(t *testing.T) {
	s := testSelection(t)
	local, incoming := s.Text()
	if !slices.Equal(s.Options(), []string{"a=1", "b=2"}) {
		t.Fatal(s.Options())
	}
	keep := map[int]bool{1: true, 999: true}
	if s.Preview(keep) != local+"b=2\n" {
		t.Fatal(s.Preview(keep))
	}
	if err := s.Apply(t.Context(), nil); err == nil {
		t.Fatal("allowed empty draft")
	}
	if err := s.Apply(t.Context(), keep); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(s.opts.ArchiveDir, "etc/service")
	for path, want := range map[string]string{s.candidate.Current: s.Preview(keep), base: local, base + ".dist": incoming} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", path, got, err)
		}
	}
	if _, err := os.Stat(s.candidate.New); !os.IsNotExist(err) {
		t.Fatal("incoming left behind", err)
	}
	if err := s.Apply(t.Context(), keep); err == nil {
		t.Fatal("replayed review")
	}
}

func TestSelectionRefusesChangedInputs(t *testing.T) {
	for _, name := range []string{"incoming", "distribution", "local", "older", "manual", "hook"} {
		t.Run(name, func(t *testing.T) {
			s := testSelection(t)
			c := s.candidate
			path := map[string]string{"incoming": c.New, "local": c.Current, "distribution": filepath.Join(s.opts.ArchiveDir, "etc/service.dist"), "older": filepath.Join(filepath.Dir(c.New), "._cfg0000_service"), "manual": mergedPath(c.New)}[name]
			if name == "hook" {
				writeFixture(t, filepath.Join(s.opts.HookDir, "edit"), "#!/bin/sh\nif [ \"$1\" = pre-update ]; then echo edited > \"$2\"; fi\n", 0700)
			} else {
				writeFixture(t, path, "edited=yes\n", 0600)
			}
			if err := s.Apply(t.Context(), map[int]bool{0: true}); err == nil {
				t.Fatal("stale draft applied")
			}
			want, _ := s.Text()
			if name == "local" {
				want = "edited=yes\n"
			}
			if name == "hook" {
				want = "edited\n"
			}
			if got, err := os.ReadFile(c.Current); err != nil || string(got) != want {
				t.Fatalf("local %q %v", got, err)
			}
			if _, err := os.Stat(c.New); err != nil {
				t.Fatal(err)
			}
			if path != "" {
				if got, err := os.ReadFile(path); err != nil || string(got) != "edited=yes\n" {
					t.Fatalf("lost edit: %q %v", got, err)
				}
			}
		})
	}
}

func TestSelectionRespectsFrozenAndCancelled(t *testing.T) {
	s := testSelection(t)
	opts := s.opts
	opts.FrozenFiles = []string{"/etc/service"}
	if _, err := ReviewOptions(opts, s.candidate); err == nil {
		t.Fatal("allowed frozen update")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Apply(ctx, map[int]bool{0: true}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(opts.ArchiveDir, "etc/service")); !os.IsNotExist(err) {
		t.Fatal("cancelled operation wrote backup", err)
	}
}
