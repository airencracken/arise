package planvalidate

import (
	"testing"

	"github.com/airencracken/arise/internal/depstring"
)

func TestPMSPhaseAvailability(t *testing.T)     { checkPhaseAvailability(t, "pms") }
func TestRelaxedPhaseAvailability(t *testing.T) { checkPhaseAvailability(t, "portage") }

func checkPhaseAvailability(t *testing.T, mode string) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND", "RDEPEND", "PDEPEND"} {
				if api == "7" && class == "IDEPEND" {
					continue
				}
				t.Run(class, func(t *testing.T) {
					tool := pkg("cat/tool-2", nil)
					client := pkg("cat/client-1", map[string]string{class: "cat/tool"})
					for _, p := range []*Package{&tool, &client} {
						p.EAPI = api
						p.Authority = AuthorityEvaluated
					}
					f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"cat/tool", "cat/client"}, Strictness: mode}, DomainsAliasToRoot: true, Available: []Package{tool, client}}
					assert := func(label string, want bool, steps ...Action) {
						t.Helper()
						result := ValidateFinalState(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)})
						if result.Valid != want || (!want && !hasViolation(result, "phase-order")) {
							t.Errorf("%s expected valid=%t, got %+v", label, want, result)
						}
					}
					a := Action{Kind: ActionInstall, ID: "client", Package: client}
					b := Action{Kind: ActionInstall, ID: "tool", Package: tool}
					assert("reversed", class == "PDEPEND", a, b)
					assert("parallel", class == "PDEPEND", b, a)
					a.Prerequisites = []string{"tool"}
					assert("ordered", true, b, a)
					a.Prerequisites = nil
					a.Package.MergeType = "binary"
					f.Available[1] = a.Package
					assert("binary", class == "PDEPEND" || class == "DEPEND" || class == "BDEPEND", b, a)
					a.Package.MergeType = ""
					f.Available[1] = a.Package
					b.Package.Dependencies = map[string]string{"RDEPEND": "cat/client"}
					f.Available[0] = b.Package
					b.Prerequisites = []string{"client"}
					assert("cycle", class == "PDEPEND" || class == "RDEPEND" && (api == "7" || mode == "portage"), a, b)
					b.Package.Dependencies = map[string]string{"IDEPEND": "cat/client"}
					f.Available[0] = b.Package
					assert("install tool cannot create an EAPI 7 back edge", class == "PDEPEND" || class == "RDEPEND" && api != "7" && mode == "portage", a, b)
					b.Package.Dependencies = map[string]string{"PDEPEND": "cat/client"}
					f.Available[0] = b.Package
					assert("only post points back", class == "PDEPEND", a, b)
					old := pkg("cat/tool-1", nil)
					f.Installed = []Package{old}
					b.Replaces = old.CPV
					assert("installed provider", true, a, b)
					client.Dependencies[class] = ">=cat/tool-2"
					assert("installed too old", class == "PDEPEND", a, b)
				})
			}
		})
	}
}

func TestPMSPhaseAlternatives(t *testing.T)     { checkPhaseAlternatives(t, "pms") }
func TestRelaxedPhaseAlternatives(t *testing.T) { checkPhaseAlternatives(t, "portage") }

func checkPhaseAlternatives(t *testing.T, mode string) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			client := pkg("cat/client-1", map[string]string{"RDEPEND": "enabled? ( || ( ( cat/tool:0[ready] cat/bridge ) cat/missing ) )"})
			client.IUse = map[string]bool{"enabled": true}
			client.Use = map[string]bool{"enabled": true}
			tool := pkg("cat/tool-2", nil)
			tool.IUse = map[string]bool{"ready": true}
			tool.Use = map[string]bool{"ready": true}
			bridge := pkg("cat/bridge-1", nil)
			for _, p := range []*Package{&client, &tool, &bridge} {
				p.EAPI, p.Authority = api, AuthorityEvaluated
			}
			f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"cat/client", "cat/bridge", "cat/tool"}, Strictness: mode}, DomainsAliasToRoot: true, Available: []Package{tool, bridge, client}}
			steps := []Action{
				{ID: "t", Kind: ActionInstall, Package: tool},
				{ID: "b", Kind: ActionInstall, Package: bridge, Prerequisites: []string{"t"}},
				{ID: "c", Kind: ActionInstall, Package: client, Prerequisites: []string{"b"}},
			}
			check := func(label string, want bool) {
				t.Helper()
				result := ValidateFinalState(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)})
				if result.Valid != want || !want && !hasViolation(result, "phase-order") {
					t.Errorf("%s: want valid %v, got %+v", label, want, result)
				}
			}
			check("transitive wait", true)
			steps[1].Prerequisites = nil
			check("half an alternative", false)
			client.Use["enabled"] = false
			check("inactive guard", true)
			client.Use["enabled"] = true
			old := pkg("cat/tool-1", nil)
			old.EAPI, old.IUse, old.Use = api, tool.IUse, map[string]bool{"ready": false}
			f.Installed = []Package{old}
			steps[0].Replaces = old.CPV
			check("incompatible old flags", false)
			old.Use["ready"] = true
			check("compatible old flags", true)
			steps[0].Replaces = ""
			f.Installed[0].Slot = "1"
			check("other slot", false)
		})
	}
}

// A single indirect loss must not trigger a second full validation for
// every unrelated, already usable upgrade in the plan.
func TestOrdinaryUpgradeSkipsQueueProbe(t *testing.T) {
	old := pkg("cat/lib-1", nil)
	lib, client := pkg("cat/lib-2", nil), pkg("cat/client-2", nil)
	f := Fixture{Installed: []Package{old}}
	order := indexPhaseTransitions(&f, []Action{
		{Kind: ActionInstall, Package: lib, Replaces: old.CPV},
		{Kind: ActionInstall, Package: client},
	})
	state := newPackageState([]Package{lib, client})
	state.phaseClass, state.order = "RDEPEND", order
	order.withheld = []bool{false, false}
	calls := 0
	order.queued = func(provider, consumer int) bool { calls++; return true }
	node, err := depstring.Parse("cat/lib")
	if err != nil {
		t.Fatal(err)
	}
	var issues []Violation
	if !validateNode(node, client, state, &issues) || calls != 0 {
		t.Fatalf("ordinary provider: %v, %d queue probes", issues, calls)
	}
	// A blocked member of a deferred cycle really can need the probe.
	at := 1
	order.consumer = &at
	order.blocked = map[int]bool{0: true}
	if !validateNode(node, client, state, &issues) || calls != 1 {
		t.Fatalf("queued old provider: %v, %d queue probes", issues, calls)
	}
}

func TestPreviousBootstrap(t *testing.T) {
	for _, tc := range []struct {
		class, need, replaces string
		want                  bool
	}{
		{"BDEPEND", "=cat/tool-1", "cat/tool-1", true},
		{"DEPEND", "=cat/tool-1", "cat/tool-1", true},
		{"BDEPEND", "=cat/tool-1", "", false},
		{"BDEPEND", "=cat/tool-1[debug]", "cat/tool-1", false},
		{"BDEPEND", "=cat/tool-1:=", "cat/tool-1", false},
		{"BDEPEND", "=cat/tool-0", "cat/tool-1", false},
		{"RDEPEND", "=cat/tool-1", "cat/tool-1", false},
		{"PDEPEND", "=cat/tool-1", "cat/tool-1", false},
	} {
		for _, mode := range []string{"pms", "portage"} {
			old := pkg("cat/tool-1", nil)
			next := pkg("cat/tool-2", map[string]string{tc.class: tc.need})
			next.EAPI, next.Authority = "8", AuthorityEvaluated
			f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"=cat/tool-2"}, Strictness: mode}, DomainsAliasToRoot: true, Installed: []Package{old}, Available: []Package{next}}
			steps := []Action{{Kind: ActionInstall, ID: "tool", Package: next, Replaces: tc.replaces}}
			result := ValidateFinalState(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)})
			if result.Valid != tc.want {
				t.Errorf("%s %+v: %+v", mode, tc, result)
			}
			if tc.want {
				f.DomainsAliasToRoot = false
				f.Domains = map[string][]Package{DomainBroot: {}, DomainSysroot: {}}
				if check := ValidateFinalState(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)}); check.Valid {
					t.Errorf("%s %+v: target predecessor used in a separate build root", mode, tc)
				}
			}
		}
	}
}
