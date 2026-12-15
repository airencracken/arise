package resolve

import "testing"

// The compiler was upgraded before this transaction. Its historical build
// users aren't runtime damage and shouldn't enter an unrelated repair.
func TestCompleteGraphUnrelatedStaleBuildBinding(t *testing.T) {
	for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND", "RDEPEND", "PDEPEND"} {
		t.Run(class, func(t *testing.T) {
			g := makeGraph()
			pkg(g, "dev-lang/compiler", "2", "0", "2", true, nil)
			pkg(g, "app-misc/repair", "1", "0", "", false, nil)
			c := pkg(g, "app-misc/consumer", "1", "0", "", true, nil)
			c.Available, c.DependencyMetadataKnown = true, true
			c.InstalledEAPI, c.EAPI = "8", "8"
			const old, current = "dev-lang/compiler:0/1=", "dev-lang/compiler:="
			switch class {
			case "DEPEND":
				c.InstalledDepend, c.Depend = old, current
			case "BDEPEND":
				c.InstalledBdepend, c.Bdepend = old, current
			case "IDEPEND":
				c.InstalledIdepend, c.Idepend = old, current
			case "RDEPEND":
				c.InstalledRdepend, c.Rdepend = old, current
			case "PDEPEND":
				// Preserve the stale historical record. The replacement
				// ebuild must use a legal post dependency (PMS 8.3.3).
				c.InstalledPdepend, c.Pdepend = old, "dev-lang/compiler:0"
			}
			cfg := DefaultResolveConfig()
			cfg.CompleteGraph = true
			result, err := Resolve(g, []string{"app-misc/repair"}, cfg)
			if err != nil || !result.Verified {
				t.Fatalf("repair did not resolve: %v, %+v", err, result)
			}
			want := class == "RDEPEND" || class == "PDEPEND"
			if actionForCP(result.Install, "app-misc/consumer") != want {
				t.Fatalf("consumer rebuild should be %v, got %+v", want, result.Install)
			}
		})
	}
}

func TestStaleBuildBindingRespectsRequestedConsumerSlot(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-lang/compiler", "2", "0", "2", true, nil)
	for _, slot := range []string{"1", "2"} {
		c := pkg(g, "app-misc/consumer", slot, slot, "", true, nil)
		c.Available, c.DependencyMetadataKnown = true, true
		c.InstalledEAPI, c.EAPI = "8", "8"
		c.InstalledBdepend, c.Bdepend = "dev-lang/compiler:0/1=", "dev-lang/compiler:="
	}
	cfg := DefaultResolveConfig()
	cfg.CompleteGraph, cfg.Update = true, true
	cfg.WorldSet = &WorldSet{Entries: []string{"app-misc/consumer:1"}}
	for _, target := range []string{"app-misc/consumer:1", "@world"} {
		result, err := Resolve(g, []string{target}, cfg)
		if err != nil || !result.Verified || len(result.Install) != 1 || !hasAction(result.Install, "app-misc/consumer-1", "reinstall") {
			t.Fatalf("wrong rebuild for %s: %+v, %v", target, result, err)
		}
	}
}

func TestCompleteGraphBuildBindingChangedByThisTransaction(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-lang/compiler", "1", "0", "1", true, nil)
	pkg(g, "dev-lang/compiler", "2", "0", "2", false, nil)
	c := pkg(g, "app-misc/consumer", "1", "0", "", true, nil)
	c.Available, c.DependencyMetadataKnown = true, true
	c.InstalledEAPI, c.EAPI = "8", "8"
	c.InstalledBdepend, c.Bdepend = "dev-lang/compiler:0/1=", "dev-lang/compiler:="
	cfg := DefaultResolveConfig()
	cfg.CompleteGraph, cfg.Update = true, true
	result, err := Resolve(g, []string{"dev-lang/compiler"}, cfg)
	if err != nil || !result.Verified || !hasAction(result.Install, "dev-lang/compiler-2", "update") || !hasAction(result.Install, "app-misc/consumer-1", "reinstall") {
		t.Fatalf("compiler upgrade missed a bound consumer: %+v, %v", result, err)
	}
}
