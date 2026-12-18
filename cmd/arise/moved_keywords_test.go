package main

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func TestMovedKeywordHints(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	g := resolve.NewDepGraph()
	pkg := g.AddVersionFromRepository("new/pkg", "1", "0", "", true, nil, "", "gentoo")
	cfg := &portage.Config{PackageAcceptKeywords: map[string]string{"cat/old": "~amd64"}}
	result := &resolve.ResolveResult{ConflictDetails: []resolve.ConflictDetail{{
		Kind: "slot-conflict", Package: "cat/lib", Requirements: []resolve.ConflictRequirement{{Reason: "dependency of new/pkg"}},
	}}}
	got := movedKeywordHints(g, cfg, result)
	if len(got) != 1 || !strings.Contains(got[0], "cat/old to new/pkg") {
		t.Fatal(got)
	}
	pkg.Repository = "foreign"
	if got := movedKeywordHints(g, cfg, result); len(got) != 0 {
		t.Fatal(got)
	}
	pkg.Repository = "gentoo"
	cfg.PackageAcceptKeywords["new/pkg"] = "~amd64"
	if got := movedKeywordHints(g, cfg, result); len(got) != 0 {
		t.Fatal(got)
	}
}
