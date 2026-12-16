package portage

import "testing"

func TestPMSKeywordPolicy(t *testing.T) {
	for _, tc := range []struct {
		arch, keywords  string
		policy          []string
		visible, stable bool
	}{
		{"amd64", "amd64 -*", nil, true, true},
		{"amd64", "-* amd64", nil, true, true},
		{"amd64", "~amd64 -*", []string{"~amd64"}, true, false},
		{"amd64", "amd64 OTHER", nil, true, true},
		{"Test_A-1", "Test_A-1", nil, true, true},
		{"Test_A-1", "~Test_A-1", []string{"~Test_A-1"}, true, false},
		{"Test_A-1", "test_a-1", nil, false, false},
		{"amd64", "amd64 -* arm64", []string{"~amd64", "arm64"}, true, false},
		{"amd64", "-amd64 -*", []string{"*", "~*"}, false, false},
		{"amd64", "-amd64", []string{"**"}, true, false},
		{"amd64", "", []string{"**"}, true, false},
		{"amd64", "", []string{"*", "~*"}, false, false},
		{"amd64", "amd64", []string{"-*", "arm64"}, false, false},
		{"amd64", "amd64", []string{"~*"}, true, false},
		{"amd64", "arm64", []string{"*"}, true, true},
		{"amd64", "~arm64", []string{"*"}, false, false},
		{"amd64", "-arm64 ~arm64", []string{"~*"}, true, false},
		{"amd64", "amd64 ~arm64", []string{"~arm64"}, true, false},
		{"amd64", "amd64 ~arm64", []string{"~arm64", "-~arm64"}, true, true},
		{"amd64", "amd64 --bad", []string{"**"}, false, false},
		{"amd64", "amd64 -~arm", []string{"**"}, false, false},
		{"amd64", "amd64 *", []string{"**"}, false, false},
		{"amd64", "amd64 ~*", []string{"**"}, false, false},
		{"", "amd64", []string{"**"}, false, false},
	} {
		cfg := &Config{ACCEPT_KEYWORDS: tc.policy}
		got := cfg.KeywordAcceptedFor("cat/pkg-1", "0", "repo", tc.keywords, tc.arch)
		scanned := cfg.VisibilityFilter(tc.arch)("cat/pkg", "cat/pkg-1", "0", "repo", tc.keywords)
		stable := cfg.StableKeywordFor("cat/pkg-1", "0", "repo", tc.keywords, tc.arch)
		if got != tc.visible || scanned != tc.visible || stable != tc.stable {
			t.Errorf("arch %s keywords %q policy %v: visible=%t scan=%t stable=%t want visible=%t stable=%t", tc.arch, tc.keywords, tc.policy, got, scanned, stable, tc.visible, tc.stable)
		}
	}
}

func BenchmarkKeywordPolicy(b *testing.B) {
	cfg := &Config{ACCEPT_KEYWORDS: []string{"amd64"}, PackageAcceptKeywordRules: []PackageUseRule{{Atom: "=cat/pkg-2:0/1::repo", Flags: []string{"~amd64"}}}}
	const keywords = "amd64 ~arm ~arm64 ~hppa ~loong ~mips ~ppc ~ppc64 ~riscv ~s390 ~sparc ~x86"
	b.ReportAllocs()
	for b.Loop() {
		if !cfg.KeywordAcceptedFor("cat/pkg-2", "0/1", "repo", keywords, "amd64") || cfg.StableKeywordFor("cat/pkg-2", "0/1", "repo", keywords, "amd64") {
			b.Fatal("wrong keyword outcome")
		}
	}
}

func TestPMSKeywordLongRevision(t *testing.T) {
	const cpv = "cat/pkg-1-r123456789012345678901234567890"
	rule := PackageUseRule{Atom: "=" + cpv, Flags: []string{"feature"}}
	cfg := &Config{PackageUseRules: []PackageUseRule{rule}, PackageAcceptKeywordRules: []PackageUseRule{{Atom: rule.Atom, Flags: []string{"~amd64"}}}}
	if !cfg.KeywordAcceptedFor(cpv, "0", "repo", "~amd64", "amd64") || !cfg.VisibilityFilter("amd64")("cat/pkg", cpv, "0", "repo", "~amd64") {
		t.Error("valid revision rejected")
	}
	if !validStableRule(rule.Atom+" feature", true) {
		t.Error("profile rejected valid revision")
	}
	enabled := map[string]bool{}
	cfg.NewUseIndex().Apply("cat/pkg", cpv, "0", "repo", false, func(name string, on bool) { enabled[name] = on })
	if !enabled["feature"] {
		t.Error("use index dropped valid atom")
	}
	if !cfg.EffectiveUseFor(cpv, "0", "repo")["feature"] {
		t.Error("direct query dropped valid atom")
	}
}

func TestKeywordChanges(t *testing.T) {
	cfg := &Config{}
	for _, tc := range []struct {
		keywords string
		visible  bool
	}{
		{"amd64 -amd64", false}, {"-amd64 amd64", true}, {"amd64 -* -amd64", false}, {"amd64 -* -arm64", true},
	} {
		if got := cfg.KeywordAcceptedFor("cat/pkg-1", "0", "repo", tc.keywords, "amd64"); got != tc.visible {
			t.Errorf("%s visibility = %t", tc.keywords, got)
		}
	}
}
