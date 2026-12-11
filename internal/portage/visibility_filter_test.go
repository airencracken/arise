package portage

import "testing"

func TestVisibilityFilterMatchesFullPolicy(t *testing.T) {
	for _, cfg := range []*Config{
		{PackageMask: []string{"=cat/pkg-2:0::test"}, PackageUnmask: []string{"cat/pkg:1"}},
		{PackageMaskRules: []PackageMaskRule{{Atom: "cat/pkg:1"}}, PackageAcceptKeywordRules: []PackageUseRule{{Atom: "=cat/pkg-2::test", Flags: []string{"~amd64"}}}},
		{PackageMask: []string{"*/*"}, PackageUnmask: []string{"cat/pkg"}},
		{PackageAcceptKeywordRules: []PackageUseRule{{Atom: "*/*", Flags: []string{"~amd64"}}, {Atom: "cat/pkg", Flags: []string{"-~amd64"}}}},
		{PackageAcceptKeywords: map[string]string{"cat/pkg": "~amd64"}},
	} {
		cfg.ACCEPT_KEYWORDS = []string{"amd64"}
		visible := cfg.VisibilityFilter("amd64")
		for _, cp := range []string{"cat/pkg", "cat/other"} {
			for _, repo := range []string{"test", "gentoo"} {
				for _, slot := range []string{"0", "1/2"} {
					for _, kw := range []string{"amd64", "~amd64", "-amd64", ""} {
						cpv := cp + "-2"
						want := !cfg.PackageMaskStatus(cpv, slot, repo).Masked && cfg.KeywordAcceptedFor(cpv, slot, repo, kw, "amd64")
						if got := visible(cp, cpv, slot, repo, kw); got != want {
							t.Fatalf("%s:%s::%s keywords %q got %v want %v", cpv, slot, repo, kw, got, want)
						}
					}
				}
			}
		}
	}
}
