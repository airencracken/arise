//go:build live_portage

package resolve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

// Compare expression evaluation independently of profile selection. The
// evaluators receive identical flags. Never source an ebuild to fill a cache miss.
func visitCachedExpressions(t *testing.T, field string, visit func(cpv, eapi, expr, iuse string, domain map[string]bool, implicit []string, selections [][]string)) {
	t.Helper()
	repo := os.Getenv("PORTAGE_REPO")
	if repo == "" {
		repo = "/var/db/repos/gentoo"
	}
	cfg, err := portage.LoadEffectiveConfig("/etc/portage")
	if err != nil {
		t.Fatal(err)
	}
	implicit := cfg.ImplicitIUSE()
	digests := metadata.NewEclassDigests(filepath.Join(repo, "eclass"))
	cache := filepath.Join(repo, "metadata", "md5-cache")
	paths, err := filepath.Glob(filepath.Join(cache, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(raw, []byte(field+"=")) {
			continue
		}
		cpv, err := filepath.Rel(cache, path)
		if err != nil {
			t.Fatal(err)
		}
		cat, pn, _, err := metadata.ParseCPV(cpv)
		if err != nil {
			t.Fatal(err)
		}
		source, err := os.ReadFile(filepath.Join(repo, cat, pn, filepath.Base(path)+".ebuild"))
		if err != nil {
			t.Fatal(err)
		}
		eapi := ebuild.HeaderEAPI(string(source))
		if eapi != "7" && eapi != "8" && eapi != "9" {
			continue
		}
		m := metadata.PackageMetadata{EAPI: eapi}
		if !digests.ReadMD5Cache(path, source, &m) {
			t.Fatalf("unverified cache record for %s", cpv)
		}
		expr := m.REQUIRED_USE
		if field == "LICENSE" {
			expr = m.LICENSE
			if !strings.Contains(expr, "(") {
				continue
			}
		}
		if strings.TrimSpace(expr) == "" {
			continue
		}
		domain := depstring.IUSEDefaults(m.IUSE)
		var all, defaults []string
		for flag, enabled := range domain {
			all = append(all, flag)
			if enabled {
				defaults = append(defaults, flag)
			}
		}
		slices.Sort(all)
		slices.Sort(defaults)
		for _, name := range implicit {
			domain[name] = true
		}
		if err := depstring.ValidateDeclarations(m.IUSE, ""); err != nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		count[eapi]++
		// Exercise conditional choices that the two extremes leave out.
		var mixed []string
		for i := 0; i < len(all); i += 2 {
			mixed = append(mixed, all[i])
		}
		visit(cpv, eapi, expr, m.IUSE, domain, implicit, [][]string{{}, defaults, all, mixed})
	}
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Fatalf("no EAPI %s %s expressions", eapi, field)
		}
		t.Logf("EAPI %s: %d %s records", eapi, count[eapi], field)
	}
}

func TestLiveRequiredUse(t *testing.T) {
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	var queries []string
	var answers []bool
	visitCachedExpressions(t, "REQUIRED_USE", func(cpv, eapi, expr, iuse string, domain map[string]bool, implicit []string, selections [][]string) {
		parsed, err := depstring.ParseRequiredUseFor(expr, domain)
		if err != nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		for i, flags := range selections {
			use := make(map[string]bool, len(flags))
			for _, f := range flags {
				use[f] = true
			}
			if err := enc.Encode([]any{eapi, expr, flags}); err != nil {
				t.Fatal(err)
			}
			queries = append(queries, fmt.Sprintf("EAPI %s %s (%s)", eapi, cpv, []string{"none", "defaults", "all", "alternating"}[i]))
			allowed := depstring.RequiredUseSatisfied(parsed, use)
			phaseErr := depstring.CheckPackageRequiredUse(expr, iuse, implicit, strings.Join(flags, " "))
			if (phaseErr == nil) != allowed {
				t.Fatalf("%s: resolver accepted=%t, phase check=%v", queries[len(queries)-1], allowed, phaseErr)
			}
			answers = append(answers, allowed)
		}
	})
	const portageRef = `
import json, sys, portage
from portage.dep import check_required_use
print(portage.VERSION)
for line in sys.stdin:
    eapi, expr, use = json.loads(line)
    print(int(bool(check_required_use(expr, set(use or ()), lambda flag: True, eapi=eapi))))
`
	compareRequiredUse(t, "Portage", portageRef, input.Bytes(), queries, answers)
	if os.Getenv("ARISE_COMPARE_PKGCORE") == "1" {
		const pkgcoreRef = `
import json, sys, pkgcore
from pkgcore.ebuild.eapi import get_eapi
from pkgcore.ebuild.ebuild_src import package
print(pkgcore.__version__)
for line in sys.stdin:
    eapi, expr, use = json.loads(line)
    flags = set(use or ())
    # Supply verified metadata directly, without a configured repository.
    pkg = package(None, None, "cat", "probe", "1")
    object.__setattr__(pkg, "data", {"REQUIRED_USE": expr})
    object.__setattr__(pkg, "eapi", get_eapi(eapi))
    print(int(all(rule.match(flags) for rule in pkg.required_use.evaluate_depset(flags))))
`
		compareRequiredUse(t, "pkgcore", pkgcoreRef, input.Bytes(), queries, answers)
	}
}

func compareRequiredUse(t *testing.T, tool, reference string, input []byte, queries []string, answers []bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", reference)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s comparison: %v: %.1000s", tool, err, stderr.String())
	}
	version, lines, ok := strings.Cut(string(out), "\n")
	got := strings.Fields(lines)
	if !ok || version == "" || len(got) != len(answers) {
		t.Fatalf("%s returned %d answers for %d queries, version %q", tool, len(got), len(answers), version)
	}
	failures := 0
	for i, want := range got {
		if want != "0" && want != "1" {
			t.Fatalf("%s: invalid %s response %q", queries[i], tool, want)
		}
		if answers[i] != (want == "1") {
			failures++
			if failures <= 12 {
				t.Errorf("%s: Arise %t, %s %q", queries[i], answers[i], tool, want)
			}
		}
	}
	t.Logf("%s %s: %d REQUIRED_USE comparisons, %d differences", tool, version, len(answers), failures)
}
