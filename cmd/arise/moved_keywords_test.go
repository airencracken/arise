package main

import (
	"context"
	"os"
	"path/filepath"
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
	got := movedKeywordHints(t.Context(), g, nil, resolve.ResolveConfig{PortageConfig: cfg}, result)
	if len(got) != 1 || !strings.Contains(got[0], "cat/old to new/pkg") {
		t.Fatal(got)
	}
	pkg.Repository = "foreign"
	if got := movedKeywordHints(t.Context(), g, nil, resolve.ResolveConfig{PortageConfig: cfg}, result); len(got) != 0 {
		t.Fatal(got)
	}
	pkg.Repository = "gentoo"
	cfg.PackageAcceptKeywords["new/pkg"] = "~amd64"
	if got := movedKeywordHints(t.Context(), g, nil, resolve.ResolveConfig{PortageConfig: cfg}, result); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestMovedKeywordPreviewUsesOriginalFileAndLeavesPolicyAlone(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	dir := filepath.Join(config, "package.accept_keywords")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "local")
	const original = "# keep this comment\n\ncat/old ~amd64\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".ignored"), []byte("cat/old ~x86"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update, cfg.Deep, cfg.NewUse = true, true, true
	policy := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	var err error
	policy.PackageAcceptKeywords, err = portage.ParsePackageAcceptKeywords(dir)
	if err != nil {
		t.Fatal(err)
	}
	policy.PackageAcceptKeywordRules, err = portage.ParsePackageAcceptKeywordRules(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.PortageConfig = policy
	g := resolve.NewDepGraph()
	for _, v := range []*resolve.VersionInfo{
		g.AddVersionFromRepository("new/pkg", "1", "0", "0", true, nil, "amd64", "gentoo"),
		g.AddVersionFromRepository("new/pkg", "2", "0", "0", false, nil, "~amd64", "gentoo"),
	} {
		v.EAPI = "8"
		v.DependencyMetadataKnown = true
	}
	result := &resolve.ResolveResult{ConflictDetails: []resolve.ConflictDetail{{
		Kind: "slot-conflict", Requirements: []resolve.ConflictRequirement{{Reason: "dependency of new/pkg"}},
	}}}
	hints := func(target string) string {
		return strings.Join(movedKeywordHints(t.Context(), g, []string{target}, cfg, result), "\n")
	}
	got := hints("new/pkg")
	for _, want := range []string{file + ":3", "Replace  cat/old ~amd64", "With     new/pkg ~amd64", "Verified preview with new/pkg-2", "0 removals"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if got := hints("missing/target"); strings.Contains(got, "Verified preview") || !strings.Contains(got, "Could not verify") {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != original || policy.PackageAcceptKeywordRules[0].Atom != "cat/old" || policy.PackageAcceptKeywords["cat/old"] != "~amd64" || len(policy.PackageAcceptKeywords) != 1 {
		t.Fatal("changed source policy")
	}
	if err := os.WriteFile(file, []byte(original+"cat/old -~amd64\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := hints("new/pkg"); strings.Contains(got, "Replace") || !strings.Contains(got, "Review package.accept_keywords") {
		t.Fatal(got)
	}
	policy.PackageAcceptKeywordRules, err = portage.ParsePackageAcceptKeywordRules(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := hints("new/pkg"); strings.Contains(got, "Replace") {
		t.Fatal(got)
	}
}

func TestMovedKeywordCommandPreservesConfigRoot(t *testing.T) {
	t.Setenv("ROOT", "/")
	oldVDB, oldConfig := *vdbDir, *portageConfigRoot
	defer func() { *vdbDir, *portageConfigRoot = oldVDB, oldConfig }()
	*vdbDir, *portageConfigRoot = "/var/db/pkg", "/etc/portage"
	cfg := resolve.ResolveConfig{Update: true, Deep: true, NewUse: true}
	command := func() string { return keywordPreviewCommand([]string{"@world"}, cfg) }
	if !strings.HasSuffix(command(), "arise -puDN @world") {
		t.Fatal(command())
	}
	*portageConfigRoot = "/a b/c'd"
	if !strings.Contains(command(), `--portage-config-root '/a b/c'\''d' -puDN @world`) {
		t.Fatal(command())
	}
	*portageConfigRoot = "/a\nb"
	if strings.Contains(command(), "@world") {
		t.Fatal(command())
	}
}

func movedKeywordHints(ctx context.Context, g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, r *resolve.ResolveResult) []string {
	return repairHints(repairSuggestions(ctx, nil, g, targets, cfg, r), targets, cfg)
}
