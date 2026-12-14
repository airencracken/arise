package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/recoveryset"
	"github.com/airencracken/arise/internal/resolve"
)

func TestRollbackPreviewGuardsAndOutput(t *testing.T) {
	if jsonPreviewOnly("recover", []string{"plan-rollback", "set"}) {
		t.Fatal("read-only plan requires --pretend")
	}
	provider, err := atom.Parse("cat/provider-1")
	if err != nil {
		t.Fatal(err)
	}
	added := plannedAdditions([]resolve.PkgAction{{Atom: provider, Slot: "0", Repository: "gentoo"}, {Atom: provider, InstalledVersion: "1"}, {Atom: provider, Action: "uninstall"}})
	if len(added) != 1 {
		t.Fatal(added)
	}
	for _, tc := range []struct{ name, selection, reason string }{
		{"clear", "cat/provider:1", ""},
		{"world", "cat/provider:0", "world selection"},
		{"subslot", "cat/provider:0/2", "world selection"},
		{"use", "cat/provider[ssl]", "world selection"},
		{"linkage", "", "cat/consumer-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := t.TempDir()
			writeUninstallNeeded(t, db, "cat/provider-1", "X86_64;/usr/lib/libprovider.so.1;libprovider.so.1;;libc.so.6;x86_64\n")
			if tc.name == "linkage" {
				writeUninstallNeeded(t, db, "cat/consumer-1", "X86_64;/usr/bin/consumer;;;libprovider.so.1,libc.so.6;x86_64\n")
			}
			selections := filepath.Join(t.TempDir(), "world")
			if err := os.WriteFile(selections, []byte(tc.selection+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			p := &recoveryset.RollbackPlan{Restore: &recoveryset.RestorePlan{SetID: "abc"}, Additions: []recoveryset.AdditionReview{{Addition: added[0], Status: "matched"}}, PreviewTargets: []string{"=cat/provider-1"}}
			if err := checkRollbackRemoval(p, db, selections); err != nil {
				t.Fatal(err)
			}
			var human, machine bytes.Buffer
			if err := writeRollbackPlan(&human, p, false); err != nil {
				t.Fatal(err)
			}
			if err := writeRollbackPlan(&machine, p, true); err != nil {
				t.Fatal(err)
			}
			var got recoveryset.RollbackPlan
			if err := json.Unmarshal(machine.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			allowed := tc.reason == ""
			if (len(got.PreviewTargets) == 1) != allowed || strings.Contains(human.String(), "arise --pretend uninstall =cat/provider-1") != allowed || !strings.Contains(human.String(), tc.reason) {
				t.Fatalf("unexpected preview %s / %s", human.String(), machine.String())
			}
		})
	}
}
