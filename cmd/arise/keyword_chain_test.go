package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/resolve"
)

func blockedRakudo() *exploreSession {
	_, cfg := effortFixture(0)
	g := resolve.NewDepGraph()
	add := func(cp, version, keywords, deps string) {
		v := g.AddVersionFromRepository("dev-lang/"+cp, version, "0", "0", false, map[string]bool{"moar": true}, keywords, "gentoo")
		v.EAPI, v.DependencyMetadataKnown, v.IUse, v.Rdepend = "8", true, "+moar clang", deps
	}
	add("rakudo", "2026.09", "~amd64", "~dev-lang/nqp-2026.09:0=[moar?,-clang]")
	add("nqp", "2026.09", "~amd64", "moar? ( ~dev-lang/moarvm-2026.09[clang=] )")
	add("moarvm", "2026.09", "~amd64", "")
	// Excluded versions must not consume the search budget.
	for _, v := range []string{"2026.10", "2026.11", "2026.12", "9999"} {
		add("nqp", v, "~amd64", "")
	}
	return &exploreSession{graph: g, cfg: cfg, target: "dev-lang/rakudo"}
}

func TestKeywordChain(t *testing.T) {
	s := blockedRakudo()
	targets := []string{s.target}
	lines := []string{"=dev-lang/rakudo-2026.09::gentoo ~amd64", "=dev-lang/nqp-2026.09::gentoo ~amd64", "=dev-lang/moarvm-2026.09::gentoo ~amd64"}
	for i, line := range lines {
		result, err := resolve.ResolveContext(t.Context(), s.graph, targets, s.cfg)
		if err == nil || len(result.Conflicts) == 0 {
			t.Fatalf("step %d expected blocker", i)
		}
		items := repairSuggestions(t.Context(), nil, s.graph, targets, s.cfg, result)
		if len(items) != 1 || !items[0].Verified || !items[0].RequiresApproval || items[0].Impact.Installs != 3 || items[0].Impact.Removals != 0 {
			t.Fatalf("step %d: %v, suggestions %+v", i, err, items)
		}
		hint := strings.Join(repairHints(items, targets, s.cfg), "\n")
		for j, expected := range lines {
			if (j >= i && strings.Count(hint, expected) != 1) || (j < i && strings.Contains(hint, expected)) {
				t.Fatalf("step %d: %s", i, hint)
			}
		}
		var buf bytes.Buffer
		if err := writePlanJSON(&buf, targets, s.cfg, result, err, planTimings{Suggestions: items}); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Complete bool
			Repairs  []struct {
				Kind    string
				Changes []policyChange `json:"proposed_changes"`
				Change  *policyChange  `json:"proposed_change"`
			} `json:"repair_suggestions"`
		}
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil || doc.Complete || len(doc.Repairs) != 1 {
			t.Fatal(buf.String(), err)
		}
		r := doc.Repairs[0]
		if i < 2 {
			if r.Kind != "keyword-exceptions" || r.Change != nil || len(r.Changes) != 3-i {
				t.Fatal(r)
			}
			for j, c := range r.Changes {
				if c.Family != "package.accept_keywords" || c.After != lines[i+j] {
					t.Fatal(c)
				}
			}
		} else if r.Kind != "keyword-exception" || r.Change == nil || r.Change.After != line {
			t.Fatal(r)
		}
		if len(s.cfg.PortageConfig.PackageAcceptKeywordRules) != i {
			t.Fatal("trial mutated policy")
		}
		s.cfg.PortageConfig = repairPolicy(s.cfg.PortageConfig, "package.accept_keywords "+line)
	}
	if p := s.solve(t.Context(), nil); !p.Verified || p.Builds != 3 {
		t.Fatal(p.Problem)
	}
}

func TestKeywordChainRefusesPartialAdvice(t *testing.T) {
	for _, kind := range []string{"quick", "mask", "foreign", "missing", "use"} {
		t.Run(kind, func(t *testing.T) {
			s := blockedRakudo()
			ctx := t.Context()
			var leaf *resolve.VersionInfo
			for _, v := range s.graph.Packages["dev-lang/moarvm"].Versions {
				leaf = v
			}
			switch kind {
			case "quick":
				ctx = withEffort(ctx, quickSearch)
			case "mask":
				s.cfg.PortageConfig.PackageMask = []string{"dev-lang/moarvm"}
			case "foreign":
				leaf.Keywords = "~arm64"
			case "missing":
				leaf.Rdepend = "dev-lang/missing"
			case "use":
				leaf.IUse = "+clang"
				leaf.UseFlags = map[string]bool{"clang": true}
			}
			targets := []string{s.target}
			r, err := resolve.ResolveContext(ctx, s.graph, targets, s.cfg)
			if err == nil || len(repairSuggestions(ctx, nil, s.graph, targets, s.cfg, r)) != 0 {
				t.Fatal("expected no complete keyword-only repair")
			}
		})
	}
}

func TestKeywordFailureOutput(t *testing.T) {
	s := blockedRakudo()
	targets := []string{s.target}
	result, err := resolve.ResolveContext(t.Context(), s.graph, targets, s.cfg)
	if err == nil {
		t.Fatal("expected conflict")
	}
	for _, quiet := range []bool{false, true} {
		s.cfg.Quiet = quiet
		var buf bytes.Buffer
		writeResolutionFailure(&buf, err, s.cfg, result)
		got := buf.String()
		if strings.Count(got, "no installable version") != 1 || strings.Count(got, "blocked by keyword ~amd64") != 1 || strings.Contains(got, "printf") || strings.Contains(got, "Conflicts:") == quiet {
			t.Fatal(got)
		}
		buf.Reset()
		writeResolutionFailure(&buf, errors.New("different failure"), s.cfg, result)
		if !strings.Contains(buf.String(), "different failure") {
			t.Fatal(buf.String())
		}
	}
}

func TestKeywordAppendCommand(t *testing.T) {
	for _, kind := range []string{"new", "directory", "file", "symlink", "directory-instead-of-file"} {
		t.Run(kind, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "Gentoo's config $(false)")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "package.accept_keywords")
			file := filepath.Join(dir, "rakudo")
			if kind == "file" {
				file = dir
			} else if kind != "new" {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			prior := ""
			switch kind {
			case "directory", "file":
				prior = "# saved without a newline"
				if err := os.WriteFile(file, []byte(prior), 0600); err != nil {
					t.Fatal(err)
				}
				prior += "\n"
			case "symlink":
				if err := os.Symlink("missing", file); err != nil {
					t.Fatal(err)
				}
			case "directory-instead-of-file":
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			}
			changes := []policyChange{{After: "=dev-lang/rakudo-2026.09::gentoo ~amd64"}, {After: "=dev-lang/nqp-2026.09::gentoo ~amd64"}}
			cmd := keywordAppendCommand(root, "dev-lang/rakudo", changes)
			if kind == "symlink" || kind == "directory-instead-of-file" {
				if cmd != "" {
					t.Fatal(cmd)
				}
				return
			}
			if strings.Count(cmd, ">>") != 1 || strings.Contains(cmd, "mkdir") != (kind == "new") {
				t.Fatal(cmd)
			}
			if output, err := exec.Command("sh", "-c", cmd).CombinedOutput(); err != nil {
				t.Fatal(err, string(output))
			}
			want := prior + changes[0].After + "\n" + changes[1].After + "\n"
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Fatalf("%s: %q %v", cmd, got, err)
			}
		})
	}
}

func TestExploreKeywordFix(t *testing.T) {
	s := blockedRakudo()
	base := s.solve(t.Context(), nil)
	report, err := s.checkFixes(t.Context(), exploreChoices(base, s.target), base, nil)
	if err != nil || report.KeywordRepair == nil || !report.KeywordRepair.Verified || report.Checked != 3 || len(report.Fixes) != 0 {
		t.Fatal(report, err)
	}
	for _, machine := range []bool{true, false} {
		var buf bytes.Buffer
		if err := report.write(&buf, machine); err != nil {
			t.Fatal(err)
		}
		if machine && !json.Valid(buf.Bytes()) || !strings.Contains(buf.String(), "=dev-lang/moarvm-2026.09::gentoo ~amd64") || strings.Contains(buf.String(), "printf") {
			t.Fatal(buf.String())
		}
	}
}
