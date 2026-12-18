package main

import (
	"context"
	"errors"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestCycleClosure(t *testing.T) {
	var state []planvalidate.Package
	for id, dep := range map[string]string{"lib": "", "client": "cat/lib", "plugin": "cat/client", "fallback": "|| ( cat/client cat/other )", "other": "", "broken": "cat/missing"} {
		state = append(state, planvalidate.Package{CPV: "cat/" + id + "-1", Slot: "0", EAPI: "8", Dependencies: map[string]string{"RDEPEND": dep}})
	}
	got, err := cycleClosure(t.Context(), state, []string{"cat/lib-1"})
	if err != nil || len(got) != 3 || !got["cat/lib-1"] || !got["cat/client-1"] || !got["cat/plugin-1"] {
		t.Fatalf("removal set %v, %v", got, err)
	}
	if _, err := cycleClosure(t.Context(), state, []string{"cat/absent-1"}); err == nil {
		t.Fatal("accepted phantom removal")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := cycleClosure(ctx, state, []string{"cat/lib-1"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCycleTargets(t *testing.T) {
	pkgs := []vdb.Package{{Category: "cat", Package: "app", Version: "1", Slot: "0", Repository: "gentoo"}}
	removed := map[string]bool{"cat/app-1": true}
	a, err := atom.Parse("cat/app-2")
	if err != nil {
		t.Fatal(err)
	}
	action := resolve.PkgAction{Atom: a, Slot: "0", Repository: "gentoo", InstalledVersion: "1"}
	original := []resolve.PkgAction{action}
	if _, _, err := cycleTargets(pkgs, removed, original, []string{"cat/app"}); err == nil {
		t.Fatal("unprotected system package")
	}
	_, targets, err := cycleTargets(pkgs, removed, original, nil)
	if err != nil || len(targets) != 1 || targets[0] != "=cat/app-2:0::gentoo" {
		t.Fatal(targets, err)
	}
	if checkCycleRestoration(original, original, targets) == nil {
		t.Fatal("replacement assumed removed package still present")
	}
	action.InstalledVersion = ""
	next := []resolve.PkgAction{action}
	if err := checkCycleRestoration(original, next, targets); err != nil {
		t.Fatal(err)
	}
	if checkCycleRestoration(original, nil, nil) == nil {
		t.Fatal("lost a previously proposed upgrade")
	}
	for _, field := range []*string{&next[0].Slot, &next[0].Repository} {
		prev := *field
		*field = "different"
		if checkCycleRestoration(nil, next, targets) == nil {
			t.Fatal("accepted changed target")
		}
		*field = prev
	}
}
