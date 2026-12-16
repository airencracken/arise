package resolve

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestResumeDuplicateSaveAndUnknownCompletionAreAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	item := PkgAction{Atom: mustParse("cat/pkg-1")}
	if err := SaveResume(path, &ResolveResult{Install: []PkgAction{item}}); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []struct {
		name string
		run  func() error
	}{
		{"duplicate save", func() error { return SaveResume(path, &ResolveResult{Install: []PkgAction{item, item}}) }},
		{"unknown completion", func() error { return MarkResumeComplete(path, "cat/other-1") }},
	} {
		t.Run(operation.name, func(t *testing.T) {
			if err := operation.run(); err == nil {
				t.Fatal("invalid resume mutation accepted")
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != string(original) {
				t.Fatalf("invalid mutation changed checkpoint: %q %v", got, err)
			}
		})
	}
}

func TestResumeCommitFence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	a, b := PkgAction{Atom: mustParse("cat/a-1")}, PkgAction{Atom: mustParse("cat/b-1")}
	options := &ResumeOptions{Version: 1, Root: "/", VDB: "/var/db/pkg", ConfigRoot: "/etc/portage", WorldFile: "/var/lib/portage/world", BinpkgDir: "/var/cache/binpkgs", Jobs: 2, SpaceReserve: 1}
	if err := SaveResumeWithOptions(path, &ResolveResult{Install: []PkgAction{a, b}}, []string{"cat/a"}, options); err != nil {
		t.Fatal(err)
	}
	if err := BeginResumeCommit(path, b.Atom.String()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []func() error{
		func() error { return SkipFirstResume(path) },
		func() error { return RemoveCompletedResume(path) },
		func() error { return BeginResumeCommit(path, b.Atom.String()) },
		func() error { return BeginResumeCommit(path, "cat/unknown-1") },
	} {
		if op() == nil {
			t.Fatal("unsafe mutation accepted")
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != string(data) {
			t.Fatalf("checkpoint changed %q %v", got, err)
		}
	}
	if err := MarkResumeComplete(path, a.Atom.String()); err != nil {
		t.Fatal(err)
	}
	if tasks, err := LoadResume(path); !errors.Is(err, ErrResumeFinalizing) || len(tasks) != 0 {
		t.Fatalf("offered partial resume %v: %v", tasks, err)
	}
	if err := BeginResumeCommit(path, a.Atom.String()); err == nil {
		t.Fatal("reopened completed package")
	}
	if err := MarkResumeComplete(path, b.Atom.String()); err != nil {
		t.Fatal(err)
	}
	pending, world, digest, opts, err := LoadResumeOptionsSnapshot(path)
	if err != nil || len(pending) != 0 || !slices.Equal(world, []string{"cat/a"}) || digest == "" || opts == nil || opts.Jobs != 2 {
		t.Fatalf("completion lost progress %v %v %s %+v: %v", pending, world, digest, opts, err)
	}
}
