package resolve

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestPMSDependencyFlagDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			g := makeGraph()
			node := g.AddPackage("cat/client")
			cfg := &portage.Config{MakeConf: map[string]string{"IUSE_IMPLICIT": "implicit"}, USE: []string{"unknown"}}
			r := &resolver{graph: g, portageConfig: cfg}
			for _, expr := range []string{
				"unknown? ( cat/lib )", "!unknown? ( cat/lib )",
				"off? ( unknown? ( cat/lib ) )",
				"|| ( cat/other ( cat/dep || ( cat/lib[unknown=] cat/lib2 ) ) )",
				"cat/lib[unknown?]", "cat/lib[!unknown(-)?]",
				"cat/lib[unknown(+)=]", "!!cat/lib[!unknown=]",
			} {
				// Reuse the parsed expression. A syntax cache hit does not establish
				// that the next owner has the same flag domain.
				for _, declared := range []bool{true, false, true} {
					v := &VersionInfo{Package: node, Version: mustParse("cat/client-1").Version, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Rdepend: expr, UseFlags: map[string]bool{"off": false}}
					if declared {
						v.IUse = "off -unknown"
					}
					_, err := r.dependenciesForVersion(node, v)
					if declared && err != nil || !declared && (err == nil || !strings.Contains(err.Error(), "unknown") || !strings.Contains(err.Error(), "IUSE_EFFECTIVE")) {
						t.Errorf("%s, declared=%v: %v", expr, declared, err)
					}
				}
			}
			for _, expr := range []string{"implicit? ( cat/lib )", "cat/lib[implicit=]", "cat/lib[target]", "cat/lib[-target]", "cat/lib[target(+)]"} {
				v := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Rdepend: expr, UseFlags: map[string]bool{}}
				if _, err := r.dependenciesForVersion(node, v); err != nil {
					t.Errorf("valid %s: %v", expr, err)
				}
			}
			// A global USE setting cannot introduce a declaration for an
			// authoritative recipe with no IUSE or precomputed flags.
			empty := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Depend: "unknown? ( cat/lib )"}
			if _, err := r.dependenciesForVersion(node, empty); err == nil {
				t.Error("global USE supplied a missing declaration")
			}
			v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{})
			v.DependencyMetadataKnown, v.EAPI, v.Rdepend = true, eapi, "unknown? ( cat/lib )"
			if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err == nil && p.Verified {
				t.Error("verified an invalid source recipe")
			}
		})
	}
}

func TestPMSDependencySpacing(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			g := makeGraph()
			node := g.AddPackage("cat/client")
			r := &resolver{graph: g}
			v := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, IUse: "opt"}
			for _, expr := range []string{"opt?( cat/lib )", "opt? (cat/lib )", "opt? ( cat/lib)", "||( cat/a cat/b )", "|| ( ( cat/a cat/b )cat/c )", "( cat/a )( cat/b )"} {
				v.Rdepend = expr
				if _, err := r.dependenciesForVersion(node, v); err == nil {
					t.Errorf("accepted %q", expr)
				}
			}
			v.Rdepend = "opt?\t(\n|| ( cat/lib[opt(+)?] cat/other[!opt(-)=] )\n)"
			if _, err := r.dependenciesForVersion(node, v); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPMSMetadataFlagDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, field := range []string{"LICENSE", "RESTRICT", "SRC_URI", "PROPERTIES"} {
				g := makeGraph()
				v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{"off": false})
				v.EAPI, v.DependencyMetadataKnown = eapi, true
				expr := "off? ( !bad? ( token ) )"
				switch field {
				case "LICENSE":
					v.License = expr
				case "RESTRICT":
					v.Restrict = expr
				case "SRC_URI":
					v.SrcURI = expr
				case "PROPERTIES":
					v.Properties = expr
				}
				if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err == nil && p.Verified {
					t.Errorf("accepted undeclared flag in %s", field)
				}
				v.IUse = "off bad"
				if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err != nil || !p.Verified {
					t.Errorf("declared flags in %s: %v", field, err)
				}
			}
		})
	}
}

func TestPMSSelectiveSources(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, src := range []string{"fetch+https://one/file", "mirror+mirror://group/path", "fetch+mirror+https://one/file", "mirror+bad://host/file", "off? ( fetch+https://one/file )"} {
				g := makeGraph()
				v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{"off": false})
				v.EAPI, v.DependencyMetadataKnown, v.SrcURI, v.Restrict, v.Properties = eapi, true, src, "fetch", "interactive"
				p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
				valid := eapi != "7" && src != "mirror+bad://host/file" && !strings.Contains(src, "fetch+mirror+")
				if !valid {
					if err == nil && p.Verified {
						t.Errorf("accepted %s", src)
					}
					continue
				}
				if err != nil || !p.Verified || len(p.Install) != 1 || p.Install[0].EAPI != eapi || p.Install[0].Properties != "interactive" || p.Install[0].Restrict != "fetch" {
					t.Errorf("lost policy for %s: %v", src, err)
				}
			}
		})
	}
}

func TestPMSRecipeNames(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, tc := range []struct{ field, value string }{
				{"SLOT", "+bad"}, {"subslot", "bad/name"}, {"KEYWORDS", "amd64 ~-x86"}, {"KEYWORDS", "*"}, {"KEYWORDS", "-~alpha"}, {"KEYWORDS", "amd64.linux"},
				{"IUSE", "++foo"}, {"IUSE", "-_bad"}, {"IUSE", "name.path"}, {"IUSE", "-"}, {"LICENSE", "|| ( MIT ../bad )"}, {"LICENSE", "off? ( +bad )"}, {"LICENSE", "@group"},
				{"", ""},
			} {
				g := makeGraph()
				node := g.AddPackage("cat/lib")
				r := &resolver{graph: g}
				v := &VersionInfo{Package: node, Available: true, EAPI: eapi, DependencyMetadataKnown: true,
					Slot: "_a+-.1", Subslot: "2b", Keywords: "-* amd64 ~arm64 -x86 amd64-linux _test", IUse: "off +a@b -n+x", License: "|| ( GPL-2+ off? ( _A.B ) )"}
				switch tc.field {
				case "SLOT":
					v.Slot = tc.value
				case "subslot":
					v.Subslot = tc.value
				case "KEYWORDS":
					v.Keywords = tc.value
				case "IUSE":
					v.IUse = tc.value
				case "LICENSE":
					v.License = tc.value
				}
				if _, err := r.dependenciesForVersion(node, v); (err == nil) != (tc.field == "") || err != nil && !strings.Contains(err.Error(), tc.field) {
					t.Errorf("%s %q: %v", tc.field, tc.value, err)
				}
			}
		})
	}
}

var versionOperatorCases = []struct {
	dep, accepted, rejected string
}{
	{"<cat/lib-2", "2_rc1", "2"},
	{"<=cat/lib-2", "2-r0", "2-r1"},
	{"=cat/lib-2", "2-r0", "2-r1"},
	{"=cat/lib-2.1*", "2.1.3", "2.10"},
	{"~cat/lib-2", "2-r3", "2.0"},
	{">=cat/lib-2", "2-r0", "2_rc1"},
	{">cat/lib-2", "2-r1", "2"},
	{"~cat/lib-1.01", "1.010-r1", "1.010_rc1"},
	{"=cat/lib-1.01*", "1.010-r1", "1.011-r1"},
}

func TestPMSVersionSelection(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			// A single candidate exposes both false positives and false negatives.
			// With multiple providers a higher, valid version can hide a bad match.
			for _, tc := range versionOperatorCases {
				for _, version := range []string{tc.accepted, tc.rejected} {
					g := makeGraph()
					client := pkg(g, "cat/client", "1", "0", "", false, nil)
					client.EAPI, client.DependencyMetadataKnown, client.Rdepend = eapi, true, tc.dep
					lib := pkg(g, "cat/lib", version, "0", "", false, nil)
					lib.EAPI, lib.DependencyMetadataKnown = eapi, true
					result, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
					if version == tc.rejected {
						if err == nil || !strings.Contains(err.Error(), "no installable version of cat/lib satisfies constraint "+tc.dep) {
							t.Errorf("%s with %s: expected an unsatisfied dependency, got %v", tc.dep, version, err)
						}
						continue
					}
					if err != nil || !result.Verified || !hasAction(result.Install, "cat/lib-"+version, "install") {
						t.Errorf("%s rejected %s: %v", tc.dep, version, err)
					}
				}
			}
			for _, dep := range []string{"~cat/lib-1.01_rc", "=cat/lib-1.01_rc0*", "=cat/lib-1.01*"} {
				g := makeGraph()
				client := pkg(g, "cat/client", "1", "0", "", false, nil)
				client.EAPI, client.DependencyMetadataKnown, client.Rdepend = eapi, true, dep
				for _, version := range []string{"1.010_rc0-r1", "1.010_rc0-r2", "1.011_rc", "1.1_rc", "10.01_rc"} {
					lib := pkg(g, "cat/lib", version, "0", "", false, nil)
					lib.EAPI, lib.DependencyMetadataKnown = eapi, true
				}
				result, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
				if err != nil {
					t.Fatal(err)
				}
				if !result.Verified || len(result.Install) != 2 || !hasAction(result.Install, "cat/lib-1.010_rc0-r2", "install") {
					t.Fatalf("%s: %v conflicts %v", dep, collectCPV(result.Install), result.Conflicts)
				}
			}
		})
	}
}

// Compare the standalone query used by rescue with normal package selection.
// Without an owner, no caller flag is enabled.
func TestPMSProviderQueries(t *testing.T) {
	const (
		match  = "match"
		repair = "repair"
		reject = "reject"
	)
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				suffix, iuse string
				enabled      bool
				want         string
			}{
				{":2/2[x?]", "x", false, match},
				{":2/3[x?]", "x", true, reject},
				{"[!x?]", "x", false, match},
				{"[!x?]", "x", true, repair},
				{"[x=]", "x", false, match},
				{"[!x=]", "x", false, repair},
				{"[!x(-)?]", "", false, match},
				{"[!x(+)?]", "", false, reject},
				{"[x?,!x?]", "x", false, match},
				{"[x,-x]", "x", true, reject},
				{"[-x(+)]", "x", false, match},
				{"[x(+)]", "x", false, repair},
				{"[x(+)]", "", false, match},
			} {
				g := makeGraph()
				client := pkg(g, "cat/client", "1", "0", "", false, map[string]bool{"x": false})
				dep := "cat/lib" + tc.suffix
				client.EAPI, client.DependencyMetadataKnown, client.Rdepend, client.IUse = api, true, dep, "x"
				use := map[string]bool{}
				if tc.enabled {
					use["x"] = true
				}
				lib := pkg(g, "cat/lib", "1", "2", "", false, use)
				lib.EAPI, lib.DependencyMetadataKnown, lib.IUse = api, true, tc.iuse
				if got := VersionMatchesConstraint(lib.Package.Atom, mustParse(dep), lib); got != (tc.want == match) {
					t.Errorf("query %+v got %v", tc, got)
				}
				plan, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
				if tc.want == repair {
					if err != nil || len(plan.Conflicts) != 1 || !hasAction(plan.Install, "cat/lib-1", "install") {
						t.Errorf("expected a USE repair for %+v, got %v", tc, err)
						continue
					}
					for _, action := range plan.Install {
						if enabled, declared := action.UseFlags["x"]; action.Atom.CP() == "cat/lib" && (!declared || enabled == tc.enabled) {
							t.Errorf("missing USE change for %+v", tc)
						}
					}
				} else if tc.want == match {
					if err != nil || !plan.Verified || !hasAction(plan.Install, "cat/lib-1", "install") {
						t.Errorf("resolve %+v: %v", tc, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "no installable version of cat/lib satisfies constraint") {
					t.Errorf("expected provider rejection for %+v, got %v", tc, err)
				}
			}
		})
	}
}

func TestPMSProviderRepair(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			// Prefer the newest repairable version. The newer version cannot
			// supply y unless the dependency provides a matching default.
			for _, tc := range []struct {
				expr, exclude, want string
				wantY               bool
			}{
				{"x,-y", "", "1", false}, {"x,y(+)", "", "2", false}, {"x,-y(-)", "", "2", false},
				{"x,-y(+)", "", "1", false}, {"x,y(-)", "", "1", true}, {"x,-x", "", "", false},
				{"x,y(+)", "=cat/lib-2", "1", true},
			} {
				g := makeGraph()
				client := pkg(g, "cat/client", "1", "0", "", false, nil)
				client.EAPI, client.DependencyMetadataKnown, client.Rdepend = api, true, "cat/lib["+tc.expr+"]"
				for _, v := range []string{"1", "2"} {
					use := map[string]bool{"x": false}
					iuse := "x"
					if v == "1" {
						use["y"] = false
						iuse = "x y"
					}
					lib := pkg(g, "cat/lib", v, "0", "", false, use)
					lib.EAPI, lib.DependencyMetadataKnown, lib.IUse = api, true, iuse
				}
				cfg := DefaultResolveConfig()
				if tc.exclude != "" {
					cfg.Exclude = []string{tc.exclude}
				}
				plan, err := Resolve(g, []string{"cat/client"}, cfg)
				if tc.want == "" {
					if err == nil || !strings.Contains(err.Error(), "no installable version of cat/lib satisfies constraint") {
						t.Errorf("%s: expected rejection before proposing changes, got %v", tc.expr, err)
					}
					continue
				}
				if err != nil || !hasAction(plan.Install, "cat/lib-"+tc.want, "install") || len(plan.Conflicts) != 1 {
					t.Errorf("%s: wanted repair of %s, got %v", tc.expr, tc.want, err)
					continue
				}
				for _, action := range plan.Install {
					if y, declared := action.UseFlags["y"]; action.Atom.CP() == "cat/lib" && (!action.UseFlags["x"] || y != tc.wantY || declared != (tc.want == "1")) {
						t.Errorf("%s: incorrect proposed flags %v", tc.expr, action.UseFlags)
					}
				}
			}
		})
	}
}

func TestPMSNoReplaceVersions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, version := range []string{"1.0", "01.000-r00", "1.0-r1"} {
				g := makeGraph()
				old := pkg(g, "cat/lib", "1.0", "0", "", true, nil)
				next := pkg(g, "cat/lib", version, "0", "", false, map[string]bool{"new": false})
				old.EAPI, next.EAPI = api, api
				next.RepositoryPriority = 1
				cfg := DefaultResolveConfig()
				cfg.NoReplace, cfg.NewUse, cfg.Update = true, true, true
				result, err := Resolve(g, []string{"cat/lib"}, cfg)
				if err != nil {
					t.Fatal(err)
				}
				if (len(result.Install) > 0) != (version == "1.0-r1") {
					t.Errorf("--noreplace 1.0 -> %s planned %v", version, collectCPV(result.Install))
				}
			}
		})
	}
}
