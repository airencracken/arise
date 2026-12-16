//go:build live_portage

package planadapter

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"testing"
)

// Report cross-manager differences separately from the PMS truth table.
// Never load host configuration or source a recipe for a synthetic case.
func TestCompareUseChoices(t *testing.T) {
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	runUseChoices(t, func(api, expr, use string, allowed bool) {
		if err := enc.Encode([]any{api, expr, use, allowed}); err != nil {
			t.Fatal(err)
		}
	})
	if t.Failed() {
		return
	}
	const compare = `
import collections, json, sys, portage, pkgcore
from portage.dep import check_required_use
from pkgcore.ebuild.eapi import get_eapi
from pkgcore.ebuild.ebuild_src import package

counts = collections.Counter()
rows = set()
witnesses = collections.defaultdict(list)
for line in sys.stdin:
    api, expr, use, arise = json.loads(line)
    flags = set(use.split())
    rows.add((api, expr, use))
    p = bool(check_required_use(expr, flags, lambda flag: True, eapi=api))
    pkg = package(None, None, "cat", "probe", "1")
    object.__setattr__(pkg, "data", {"REQUIRED_USE": expr})
    object.__setattr__(pkg, "eapi", get_eapi(api))
    k = all(rule.match(flags) for rule in pkg.required_use.evaluate_depset(flags))
    if p != arise or k != arise:
        witnesses[api, expr, arise, p, k].append(use)
    for name, result in (("Portage", p), ("pkgcore", k)):
        if result != arise:
            counts[name, api, expr] += 1

if len(rows) != 3 * 3 * (32 * 8 + 8):
    raise ValueError(f"incomplete comparison, got {len(rows)} unique selections")
for name, version in (("Portage", portage.VERSION), ("pkgcore", pkgcore.__version__)):
    differences = sum(n for (tool, api, expr), n in counts.items() if tool == name)
    print(name, version, len(rows), "selections,", differences, "differences from Arise")
# Keep the smallest enabled set for each distinct decision, including
# disagreements in opposite directions on the very same expression.
for (api, expr, arise, p, k), examples in sorted(witnesses.items()):
    use = min(examples, key=lambda s: (len(s.split()), s))
    print("witness", json.dumps(dict(eapi=api, required_use=expr, use=use,
          arise=arise, portage=p, pkgcore=k, selections=len(examples))))
`
	cmd := exec.CommandContext(t.Context(), "python3.14", "-I", "-B", "-c", compare)
	cmd.Stdin = &input
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("comparison: %v\n%s", err, out)
	}
	t.Logf("\n%s", out)
}
