package main

import (
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/resolve"
)

func TestSlotMoveApproval(t *testing.T) {
	a, err := atom.Parse("app-misc/probe-2-r1")
	if err != nil {
		t.Fatal(err)
	}
	action := resolve.PkgAction{Atom: a, Action: "update", Slot: "2", InstalledVersion: "3", InstalledSlot: "2", AlsoReplacesSlot: "1"}
	if got := portagePreviousIdentity(action); got != "3:2 2-r1:1" {
		t.Errorf("predecessors: %s", got)
	}
	set := recoveryPackagesForActions("/vdb", []resolve.PkgAction{action})
	if len(set) != 2 || set[0].MovedToSlot != "2" || set[1].MovedToSlot != "" || set[0].VDBEntryPath != "/vdb/app-misc/probe-2-r1" || set[1].VDBEntryPath != "/vdb/app-misc/probe-3" {
		t.Errorf("unsafe capture order %v", set)
	}
	result := &resolve.ResolveResult{Install: []resolve.PkgAction{action}}
	digest := func() string { return canonicalPlanSHA256(nil, resolve.ResolveConfig{}, result, "state") }
	original := digest()
	result.Install[0].AlsoReplacesSlot = ""
	if digest() == original {
		t.Fatal("approval not bound to second predecessor")
	}
}
