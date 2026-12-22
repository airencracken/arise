package resolve

import (
	"strings"
	"testing"
)

func resumeProviderGraph() *DepGraph {
	g := makeGraph()
	lib := pkg(g, "dev-libs/libutf8proc", "2.11.3", "0", "2.11.3", true, nil)
	lib.Available, lib.InstalledEAPI, lib.InstalledPhaseEnvABI = false, "8", "4"
	pkg(g, "dev-libs/libutf8proc", "2.12.0", "0", "2.12.0", false, nil).EAPI = "8"
	return g
}

// The original world update retained the provider and scheduled a consumer
// rebuild. Its old removal hooks still need the installed subslot. An older
// Arise worker marker on the library must not add a new upgrade on resume.
func resumeSlotGraph() *DepGraph {
	g := resumeProviderGraph()
	svn := pkg(g, "dev-vcs/subversion", "1.14.5-r3", "0", "0", true, nil)
	svn.EAPI, svn.InstalledEAPI = "8", "8"
	svn.Available, svn.DependencyMetadataKnown, svn.InstalledDepsKnown = true, true, true
	svn.InstalledRdepend = ">=dev-libs/libutf8proc-2.5.0:0/2.11.3="
	svn.Rdepend = ">=dev-libs/libutf8proc-2.5.0:="
	svn.Depend = svn.Rdepend
	return g
}

func TestResumeSatisfiedSlotOperator(t *testing.T) {
	const target = "=dev-vcs/subversion-1.14.5-r3:0"
	const upgrade = "=dev-libs/libutf8proc-2.12.0:0/2.12.0"
	for _, tc := range []struct {
		name    string
		targets []string
	}{
		{"retained library", []string{target}},
		{"saved upgrade first", []string{upgrade, target}},
		{"saved upgrade last", []string{target, upgrade}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultResolveConfig()
			cfg.Resume = true
			result, err := Resolve(resumeSlotGraph(), tc.targets, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.targets) == 1 {
				if !result.Verified || len(result.Install) != 1 || len(result.Uninstall) != 0 ||
					!hasAction(result.Install, "dev-vcs/subversion-1.14.5-r3", "reinstall") || result.DeferredUpdates != nil {
					t.Fatalf("resume widened the checkpoint: %+v, conflicts %v", result.Install, result.Conflicts)
				}
				return
			}
			if result.Verified || result.DeferredUpdates != nil || !strings.Contains(strings.Join(result.Conflicts, " "), "pkg_postrm") {
				t.Fatalf("expected saved provider conflict, got %+v", result)
			}
			cfg.Strictness = StrictnessPortage
			result, err = Resolve(resumeSlotGraph(), tc.targets, cfg)
			if err != nil || result.Verified || len(result.Install) != 2 || !strings.Contains(strings.Join(result.Conflicts, " "), "pkg_postrm") {
				t.Fatalf("relaxed resume: %v %+v", err, result)
			}
		})
	}
}

func TestResumeNeedsNewSubslotProvider(t *testing.T) {
	g := resumeProviderGraph()
	client := pkg(g, "app-misc/new", "1", "0", "0", false, nil)
	client.EAPI, client.DependencyMetadataKnown = "8", true
	client.Rdepend = ">=dev-libs/libutf8proc-2.12.0:="
	cfg := DefaultResolveConfig()
	cfg.Resume = true
	result, err := Resolve(g, []string{"=app-misc/new-1:0"}, cfg)
	if err != nil || !result.Verified || !hasAction(result.Install, "dev-libs/libutf8proc-2.12.0", "update") {
		t.Fatalf("needed provider upgrade missing: %v %+v", err, result)
	}
}

func TestResumeCompatibleProviderUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name    string
		targets []string
		update  bool
	}{
		{"saved later", []string{"=app-misc/client-1:0", "=dev-libs/libutf8proc-2.12.0:0/2.12.0"}, false},
		{"saved earlier", []string{"=dev-libs/libutf8proc-2.12.0:0/2.12.0", "=app-misc/client-1:0"}, false},
		{"explicit deep update", []string{"=app-misc/client-1:0"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := resumeProviderGraph()
			client := pkg(g, "app-misc/client", "1", "0", "0", false, nil)
			client.EAPI, client.DependencyMetadataKnown = "8", true
			client.Depend, client.Rdepend = "dev-libs/libutf8proc:=", "dev-libs/libutf8proc:="
			cfg := DefaultResolveConfig()
			cfg.Resume, cfg.Deep, cfg.Update = true, tc.update, tc.update
			result, err := Resolve(g, tc.targets, cfg)
			if err != nil || !result.Verified || len(result.Install) != 2 || result.Install[0].Atom.CPV() != "dev-libs/libutf8proc-2.12.0" || result.Install[1].Atom.CPV() != "app-misc/client-1" {
				t.Fatalf("expected provider before consumer: %v %+v", err, result)
			}
		})
	}
}
