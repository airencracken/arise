package resolve

import (
	"slices"
	"strings"
	"testing"
)

func TestGraphNormalizesCombinedSlotMetadata(t *testing.T) {
	g := makeGraph()
	version := pkg(g, "dev-libs/provider", "1", "0/abi", "", false, nil)
	if version.Slot != "0" || version.Subslot != "abi" || len(g.Packages["dev-libs/provider"].Slots["0"]) != 1 {
		t.Fatalf("combined slot metadata was not normalized: %#v", version)
	}
}

func TestCompleteGraphNewProviderSlotDoesNotRebuildRetainedSlotConsumer(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/provider", "1", "1", "1", true, nil)
	pkg(g, "dev-libs/provider", "2", "2", "2", false, nil)
	consumer := pkg(g, "app-misc/consumer", "1", "0", "0", true, nil)
	consumer.Available, consumer.DependencyMetadataKnown = true, true
	consumer.EAPI, consumer.InstalledEAPI = "8", "8"
	consumer.Rdepend, consumer.InstalledRdepend = "dev-libs/provider:1=", "dev-libs/provider:1/1="
	cfg := DefaultResolveConfig()
	cfg.Update, cfg.CompleteGraph = true, true
	result, err := Resolve(g, []string{"dev-libs/provider:2"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || len(result.Install) != 1 || result.Install[0].Atom.CPV() != "dev-libs/provider-2" {
		t.Fatalf("new parallel slot rebuilt an unaffected consumer: actions=%v conflicts=%v", collectCPV(result.Install), result.Conflicts)
	}
}

func TestCompleteGraphRepairsStaleBindingInLowerConsumerSlot(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/provider", "2", "0", "current", true, nil)
	for _, slot := range []string{"1", "2"} {
		consumer := pkg(g, "app-misc/consumer", slot, slot, "0", true, nil)
		consumer.Available, consumer.DependencyMetadataKnown = true, true
		consumer.EAPI, consumer.InstalledEAPI = "8", "8"
		consumer.Rdepend = "dev-libs/provider:="
		consumer.InstalledRdepend = "dev-libs/provider:0/current="
		if slot == "1" {
			consumer.InstalledRdepend = "dev-libs/provider:0/old="
		}
	}
	cfg := DefaultResolveConfig()
	cfg.Update, cfg.CompleteGraph = true, true
	result, err := Resolve(g, []string{"app-misc/consumer:1"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || !hasAction(result.Install, "app-misc/consumer-1", "reinstall") || hasAction(result.Install, "app-misc/consumer-2", "reinstall") {
		t.Fatalf("stale lower slot was missed or current slot rebuilt: actions=%v conflicts=%v", collectCPV(result.Install), result.Conflicts)
	}
}

func TestCompleteGraphForeignRootProviderDoesNotRebuildRootConsumer(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/provider", "1", "0", "old", true, nil)
	next := pkg(g, "dev-libs/provider", "2", "0", "new", false, nil)
	consumer := pkg(g, "app-misc/consumer", "1", "0", "0", true, nil)
	consumer.Available, consumer.DependencyMetadataKnown = true, true
	consumer.EAPI, consumer.InstalledEAPI = "8", "8"
	consumer.Rdepend, consumer.InstalledRdepend = "dev-libs/provider:=", "dev-libs/provider:0/old="
	r := &resolver{graph: g, config: DefaultResolveConfig(), toInstall: map[string]*PkgAction{
		domainActionKey(versionActionKey("dev-libs/provider", next), DomainBROOT): {Atom: bestVersionAtom(g.Packages["dev-libs/provider"].Atom, next), Slot: "0", Domain: DomainBROOT, Action: "update"},
	}}
	r.processCompleteGraph()
	if r.packageScheduled(g.Packages["app-misc/consumer"]) {
		t.Fatal("BROOT provider update rebuilt ROOT consumer")
	}
}

func TestCompleteGraphUpdatesEachProviderAndConsumerSlot(t *testing.T) {
	for _, targets := range [][]string{
		{"dev-libs/provider:1"},
		{"dev-libs/provider:1", "dev-libs/provider:2"},
	} {
		t.Run(targets[len(targets)-1], func(t *testing.T) {
			g := makeGraph()
			pkg(g, "dev-libs/provider", "1", "1", "old1", true, nil)
			pkg(g, "dev-libs/provider", "1.1", "1", "new1", false, nil)
			pkg(g, "dev-libs/provider", "2", "2", "old2", true, nil)
			pkg(g, "dev-libs/provider", "2.1", "2", "new2", false, nil)
			var consumers []*VersionInfo
			for _, slot := range []string{"1", "2"} {
				consumer := pkg(g, "app-misc/consumer", slot, slot, "0", true, nil)
				consumers = append(consumers, consumer)
				consumer.Available, consumer.DependencyMetadataKnown = true, true
				consumer.EAPI, consumer.InstalledEAPI = "8", "8"
				consumer.Rdepend = "dev-libs/provider:" + slot + "="
				consumer.InstalledRdepend = "dev-libs/provider:" + slot + "/old" + slot + "="
			}
			cfg := DefaultResolveConfig()
			cfg.Update, cfg.CompleteGraph = true, true
			result, err := Resolve(g, targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			// With removal hooks the old consumer must leave before the old ABI.
			// Binding the new consumer requires the opposite order.
			if result.Verified || !strings.Contains(strings.Join(result.Conflicts, " "), "phase order") {
				t.Fatalf("expected an ABI ordering conflict: %+v", result)
			}
			for _, consumer := range consumers {
				consumer.InstalledNoRemovalHooks = true
			}
			result, err = Resolve(g, targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Verified || !hasAction(result.Install, "app-misc/consumer-1", "reinstall") {
				t.Fatalf("slot 1 consumer was not rebuilt: actions=%v conflicts=%v", collectCPV(result.Install), result.Conflicts)
			}
			checkConsumerPrerequisites(t, result.Install)
			if rebuilt := hasAction(result.Install, "app-misc/consumer-2", "reinstall"); rebuilt != (len(targets) == 2) {
				t.Fatalf("slot 2 rebuilt=%t, want %t: actions=%v", rebuilt, len(targets) == 2, collectCPV(result.Install))
			}
		})
	}
}

func TestShallowInstallChecksReachedStaleRuntimeBinding(t *testing.T) {
	for _, tc := range []struct {
		name, binding  string
		ignore, repair bool
	}{
		{"stale", "dev-lang/perl:0/5.42=", false, true},
		{"ignored", "dev-lang/perl:0/5.42=", true, false},
		{"inactive", "feature? ( dev-lang/perl:0/5.42= )", false, false},
		{"current", "dev-lang/perl:0/5.44=", false, false},
		{"other slot", "dev-lang/perl:1/5.42=", false, false},
		{"conditional choice", "|| ( dev-lang/perl:0/5.42= dev-lang/perl:0/5.44= )", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := makeGraph()
			pkg(g, "dev-lang/perl", "5.44", "0", "5.44", true, nil)
			for _, name := range []string{"virtual/perl-parent", "virtual/perl-other"} {
				v := pkg(g, name, "1", "0", "0", true, nil)
				v.Available, v.DependencyMetadataKnown = true, true
				v.EAPI, v.InstalledEAPI = "8", "8"
				v.Rdepend, v.InstalledRdepend = "dev-lang/perl:=", tc.binding
			}
			client := pkg(g, "dev-perl/client", "1", "0", "0", false, nil)
			client.EAPI, client.DependencyMetadataKnown, client.Rdepend = "8", true, "virtual/perl-parent"
			cfg := DefaultResolveConfig()
			cfg.Update, cfg.Deep, cfg.CompleteGraph = false, false, false
			if tc.ignore {
				cfg.IgnoreBuiltSlotOperatorDeps = "y"
			}
			result, err := Resolve(g, []string{"dev-perl/client"}, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Verified || hasAction(result.Install, "virtual/perl-parent-1", "reinstall") != tc.repair || hasAction(result.Install, "virtual/perl-other-1", "reinstall") || hasAction(result.Install, "virtual/perl-parent-2", "update") {
				t.Fatalf("actions %v conflicts %v", collectCPV(result.Install), result.Conflicts)
			}
		})
	}
}

func TestShallowBindingRepairCanReplaceObsoleteRecipeInSameSlot(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-lang/perl", "5.44", "0", "5.44", true, nil)
	old := pkg(g, "virtual/perl-compat", "1", "0", "0", true, nil)
	old.Available, old.DependencyMetadataKnown = true, true
	old.EAPI, old.InstalledEAPI = "8", "8"
	old.Rdepend, old.InstalledRdepend = "=dev-lang/perl-5.42* dev-lang/perl:=", "dev-lang/perl:0/5.42="
	next := pkg(g, "virtual/perl-compat", "2", "0", "0", false, nil)
	next.EAPI, next.DependencyMetadataKnown, next.Rdepend = "8", true, "dev-lang/perl:="
	pkg(g, "virtual/perl-compat", "3", "1", "1", false, nil)
	client := pkg(g, "dev-perl/client", "1", "0", "0", false, nil)
	client.EAPI, client.DependencyMetadataKnown, client.Rdepend = "8", true, "virtual/perl-compat"
	cfg := DefaultResolveConfig()
	cfg.Update, cfg.Deep, cfg.CompleteGraph = false, false, false
	result, err := Resolve(g, []string{"dev-perl/client"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || len(result.Install) != 2 || !hasAction(result.Install, "virtual/perl-compat-2", "update") {
		t.Fatalf("actions %v conflicts %v", collectCPV(result.Install), result.Conflicts)
	}
}

func checkConsumerPrerequisites(t *testing.T, actions []PkgAction) {
	t.Helper()
	for _, action := range actions {
		if action.Atom.CP() != "app-misc/consumer" {
			continue
		}
		found := false
		for _, provider := range actions {
			if provider.Atom.CP() == "dev-libs/provider" && provider.Slot == action.Slot && slices.Contains(action.Prerequisites, ActionIdentity(provider)) {
				found = true
			}
		}
		if !found {
			t.Fatalf("consumer %v does not wait for its new provider", action.Atom)
		}
	}
}
