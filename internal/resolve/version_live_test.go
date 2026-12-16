//go:build live_portage

package resolve

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/metadata"
)

// Check every pair within each package, including versions from different
// EAPIs. The reference parses the original CPV without Arise's boundaries.
func TestLiveVersions(t *testing.T) {
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	count := map[string]int{}
	groups := map[string][]*atom.Version{}
	pairs := 0
	check := func(cpv string, synthetic bool) {
		t.Helper()
		a, err := atom.Parse(cpv)
		if err != nil || a.Version == nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		pv, pr := atom.SplitRevision(a.Version.Raw)
		cp := a.CP()
		previous := groups[cp]
		order := make([]int, len(previous))
		for i, other := range previous {
			order[i] = a.Version.Compare(other)
			if order[i] == 0 && !synthetic {
				t.Fatalf("equivalent repository versions: %s and %s-%s", cpv, cp, other.Raw)
			}
			pairs++
		}
		if err := enc.Encode([]any{cpv, a.Category, a.Package, pv, pr, a.Version.Raw, order}); err != nil {
			t.Fatal(err)
		}
		groups[cp] = append(previous, a.Version)
	}
	visitLiveCache(t, func(cpv, _ string, m *metadata.PackageMetadata) {
		count[m.EAPI]++
		check(cpv, false)
	})
	for _, eapi := range []string{"7", "8", "9"} {
		if count[eapi] == 0 {
			t.Fatalf("missing EAPI %s", eapi)
		}
	}
	if pairs == 0 {
		t.Fatal("no repository version pairs")
	}
	livePairs := pairs
	for _, base := range []string{"0", "01", "1", "1.00", "1.01", "1.010", "1.1", "1a", strings.Repeat("8", 80)} {
		for _, suffix := range []string{"", "_alpha_pre", "_alpha0_pre0", "_beta", "_rc", "_p", "_p" + strings.Repeat("9", 80)} {
			for _, revision := range []string{"", "-r0", "-r01", "-r" + strings.Repeat("1", 80)} {
				check("arise-fixture/pms-boundary-"+base+suffix+revision, true)
			}
		}
	}
	const reference = `
import json, sys
from portage.versions import catpkgsplit, vercmp
groups = {}
for line in sys.stdin:
    cpv, cat, pn, pv, pr, pvr, actual = json.loads(line)
    split = catpkgsplit(cpv)
    if split != (cat, pn, pv, pr):
        sys.exit(f"{cpv}: {split} != {(cat, pn, pv, pr)}")
    previous = groups.setdefault((cat, pn), [])
    for other, got in zip(previous, actual, strict=True):
        order = vercmp(pvr, other)
        if order is None or (order > 0) - (order < 0) != got:
            sys.exit(f"{cpv} vs {other}: Portage {order}, Arise {got}")
    previous.append(pvr)
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", reference)
	cmd.Stdin = &input
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %.2000s", err, out)
	}
	t.Logf("versions by EAPI %v, %d repository pairs and %d synthetic pairs matched Portage", count, livePairs, pairs-livePairs)
}

// Compare manager behavior separately from the normative resolver cases.
// Differences are reported by input so that changes in either peer are visible.
func TestCompareVersionOperators(t *testing.T) {
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range versionOperatorCases {
			spec, err := atom.ParsePackageAtom(tc.dep)
			if err != nil {
				t.Fatal(err)
			}
			for _, raw := range []string{tc.accepted, tc.rejected} {
				v, err := atom.ParseVersion(raw)
				if err != nil {
					t.Fatal(err)
				}
				got := spec.MatchesVersion(v)
				if got != (raw == tc.accepted) {
					t.Fatalf("EAPI %s: %s with %s matched=%t", api, tc.dep, raw, got)
				}
				if err := enc.Encode([]any{api, tc.dep, "cat/lib-" + raw, got}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	const compare = `
import json, sys
from importlib.metadata import version
from pkgcore.ebuild.atom import atom
from pkgcore.ebuild.cpv import VersionedCPV
from portage.dep import Atom, match_from_list
print("Portage", version("portage"), "pkgcore", version("pkgcore"))
total = portage_diff = pkgcore_diff = 0
for line in sys.stdin:
    api, dep, cpv, arise = json.loads(line)
    portage = bool(match_from_list(Atom(dep, eapi=api), [cpv]))
    core = atom(dep, eapi=api).match(VersionedCPV(cpv))
    total += 1
    portage_diff += portage != arise
    pkgcore_diff += core != arise
    if portage != arise or core != arise:
        print(f"EAPI {api} {dep} {cpv}: Arise {arise}, Portage {portage}, pkgcore {core}")
print(f"{total} checks, differences from Arise: Portage {portage_diff}, pkgcore {pkgcore_diff}")
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", compare)
	cmd.Stdin = &input
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version operator comparison: %v: %s", err, out)
	}
	t.Logf("\n%s", out)
}
