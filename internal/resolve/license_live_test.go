//go:build live_portage

package resolve

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planvalidate"
)

// Compare the resolver and frozen validator for every grouped LICENSE in
// verified cache records. Export only the expression and its relevant
// inputs. These observations are differential data, not normative answers.
func TestLiveLicenseChoices(t *testing.T) {
	path := os.Getenv("PMS_LICENSE_CASES")
	var output bytes.Buffer
	enc := json.NewEncoder(&output)
	count := 0
	visitCachedExpressions(t, "LICENSE", func(cpv, eapi, expr, _ string, domain map[string]bool, _ []string, selections [][]string) {
		node, err := depstring.ParseLicenseFor(expr, domain)
		if err != nil {
			t.Fatalf("%s: %v", cpv, err)
		}
		all := node.Atoms()
		slices.Sort(all)
		all = slices.Compact(all)
		var alternate []string
		for i := 0; i < len(all); i += 2 {
			alternate = append(alternate, all[i])
		}
		// The full implicit domain is profile-specific. Include all
		// declared ebuild flags and any implicit flags used as guards.
		names := slices.Clone(selections[2])
		for token := range strings.FieldsSeq(expr) {
			if flag, ok := strings.CutSuffix(token, "?"); ok {
				names = append(names, strings.TrimPrefix(flag, "!"))
			}
		}
		slices.Sort(names)
		names = slices.Compact(names)
		declared := make(map[string]bool, len(names))
		for _, name := range names {
			declared[name] = true
		}
		section := "8.2.2"
		if strings.Contains(expr, "||") {
			section = "8.2.3"
		}
		for _, flags := range selections {
			use := map[string]bool{}
			for _, flag := range flags {
				use[flag] = true
			}
			pkg := planvalidate.Package{CPV: cpv, Slot: "0", EAPI: eapi, Authority: planvalidate.AuthorityMD5Cache, License: expr, IUse: declared, IUseEffectiveKnown: true, Use: use}
			plan := planvalidate.Plan{Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{{Kind: planvalidate.ActionInstall, Package: pkg}}}
			for _, accepted := range [][]string{nil, all, alternate} {
				policy := append([]string{"-*"}, accepted...)
				allowed := LicenseExpressionAccepted(expr, policy, use)
				f := planvalidate.Fixture{Schema: planvalidate.SchemaVersion, Request: planvalidate.Request{Operation: "install", Targets: []string{"=" + cpv}}, Available: []planvalidate.Package{pkg}, Policy: planvalidate.Policy{AcceptedLicenses: policy}}
				got := planvalidate.ValidatePlanImpact(f, plan)
				if got.Valid != allowed || !allowed && (len(got.Violations) != 1 || got.Violations[0].Kind != "license-policy-violation") {
					t.Fatalf("%s: %q USE=%v licenses=%v resolver=%v replay=%+v", cpv, expr, flags, accepted, allowed, got.Violations)
				}
				count++
				if path != "" {
					args := []string{expr, strings.Join(names, " "), strings.Join(flags, " "), strings.Join(accepted, " ")}
					if err := enc.Encode(map[string]any{"id": count, "eapi": eapi, "op": "license-match", "args": args, "section": section, "want": strconv.FormatBool(allowed)}); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	})
	t.Logf("%d license policy and USE selections", count)
	if path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = output.WriteTo(f)
		closeErr := f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	}
}
