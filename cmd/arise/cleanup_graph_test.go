package main

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
)

func TestCleanupGraphFormats(t *testing.T) {
	old := graphFormat
	t.Cleanup(func() { graphFormat = old })
	graphFormat = "dot"
	g, err := planvalidate.NewInstalledCleanupGraph([]planvalidate.Package{
		{CPV: "cat/app-1", Slot: "0", Dependencies: map[string]string{"RDEPEND": "cat/lib"}},
		{CPV: "cat/lib-1", Slot: "0"}, {CPV: "cat/user-1", Slot: "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	g.GuardRecipe("cat/user-1", "cat/lib cat/lib")
	p := cleanupPlan{cleanupPreview: cleanupPreview{
		Deselect:  []string{"cat/app"},
		Results:   []cleanupItem{{CPV: "cat/app-1", Slot: "0"}},
		Protected: []cleanupItem{{CPV: "cat/lib-1"}},
		edges:     cleanupEdges(g, map[string][]string{"cat/lib-1": {"cat/user-1"}}),
	}}
	for _, tc := range []struct {
		format string
		want   []string
	}{
		{"dot", []string{"cat/app-1 [selected]", "cat/lib-1 [keep]", "cat/user-1 [retained]", `n0 -> n1 [label="installed"]`, `n2 -> n1 [label="recipe"]`, `n2 -> n1 [label="ELF"]`}},
		{"mermaid", []string{"cat/app-1 (selected)", "cat/lib-1 (keep)", "n0 -->|installed| n1", "n2 -->|recipe| n1", "n2 -->|ELF| n1"}},
	} {
		var out strings.Builder
		if err := writeCleanupGraph(&out, p, tc.format); err != nil {
			t.Fatal(err)
		}
		for _, s := range tc.want {
			if strings.Count(out.String(), s) != 1 {
				t.Fatalf("missing or duplicate %q in %s", s, out.String())
			}
		}
	}
	p.Scope = "installed"
	p.Protected = append(p.Protected, cleanupItem{CPV: "cat/unrelated-1"})
	var out strings.Builder
	if err := writeCleanupGraph(&out, p, "dot"); err != nil || strings.Contains(out.String(), "unrelated") || strings.Contains(out.String(), "cat/user") {
		t.Fatalf("full preview: %v %s", err, out.String())
	}
	p.Blocker = "unsafe order"
	out.Reset()
	if err := writeCleanupGraph(&out, p, "dot"); err == nil || out.Len() != 0 {
		t.Fatal("blocked plan produced graph")
	}
}

func TestCleanupGraphEscaping(t *testing.T) {
	p := cleanupPlan{cleanupPreview: cleanupPreview{Protected: []cleanupItem{{CPV: "cat/bad\"]\nclick n0 \"url\""}}}}
	for _, format := range []string{"dot", "mermaid"} {
		var out strings.Builder
		if err := writeCleanupGraph(&out, p, format); err != nil || strings.Contains(out.String(), "\nclick") {
			t.Fatalf("%s %v", out.String(), err)
		}
	}
}
