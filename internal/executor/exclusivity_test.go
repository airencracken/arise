package executor

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

// The peer's files may be present throughout or absent throughout. A change
// after setup would mean a merge split the active source sequence (PMS 11.3).
func TestPMSConcurrentInstalls(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			repo, root := filepath.Join(base, "repo"), filepath.Join(base, "root")
			vdb, work := filepath.Join(root, "var/db/pkg"), filepath.Join(base, "work")
			write := func(file, body string) {
				t.Helper()
				path := filepath.Join(repo, file)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("eclass/lifecycle.eclass", `
lifecycle_pkg_setup() {
	[[ $MERGE_TYPE == source ]] || die "unexpected build-only hook"
	peer=absent
	if [[ -f $EROOT/usr/share/ordinary ]]; then peer=present; fi
}
lifecycle_pkg_postinst() {
	local now=absent
	if [[ -f $EROOT/usr/share/ordinary ]]; then now=present; fi
	[[ $now == "$peer" ]] || die "peer changed between setup and postinst"
	printf '%s\n' "$MERGE_TYPE" >> "$EROOT/observed" || die
}
EXPORT_FUNCTIONS pkg_setup pkg_postinst
`)
			plan := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
			for _, name := range []string{"ordinary", "custom"} {
				header := "EAPI=" + eapi + "\nSLOT=0\nS=$WORKDIR\n"
				if name == "custom" {
					header += "inherit lifecycle\n"
				}
				write("app-misc/"+name+"/"+name+"-1.ebuild", header+`
src_unpack() {
	saw_hook=no
	if [[ -e $EROOT/observed ]]; then saw_hook=yes; fi
}
src_compile() { sleep 0.05; }
src_install() {
	local now=no
	if [[ -e $EROOT/observed ]]; then now=yes; fi
	[[ $saw_hook == "$now" ]] || die "peer changed while compiling"
	printf '%s\n' "$PN" > "$T/$PN" || die
	insinto /usr/share
	doins "$T/$PN" || die
}
`)
				a := action(t, "app-misc/"+name+"-1")
				a.RepositoryPath, a.EAPI, a.Slot = repo, eapi, "0"
				plan.Install = append(plan.Install, a)
			}
			stages := make(map[string][]string)
			cfg := Config{Jobs: 2, Rebuild: rebuild.RebuildConfig{RootDir: root, VdbDir: vdb, WorkDirBase: work, PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journal"), PhaseProtocol: true, Repositories: []portage.RepoEntry{{Name: "test", Location: repo}}},
				OnActionStage: func(_, _ int, a resolve.PkgAction, stage string) {
					name := a.Atom.Package
					stages[name] = append(stages[name], stage)
				}}
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			if err := Execute(ctx, plan, cfg); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"ordinary", "custom"} {
				for _, stage := range []string{"package", "extract"} {
					if slices.Contains(stages[name], stage) != (name == "ordinary") {
						t.Errorf("%s stages %v", name, stages[name])
					}
				}
				if data, err := os.ReadFile(filepath.Join(root, "usr/share", name)); err != nil || string(data) != name+"\n" {
					t.Fatalf("payload %s: %q %v", name, data, err)
				}
				if data, err := os.ReadFile(filepath.Join(vdb, "app-misc", name+"-1", "EAPI")); err != nil || strings.TrimSpace(string(data)) != eapi {
					t.Fatalf("VDB %s: %q %v", name, data, err)
				}
			}
			if data, err := os.ReadFile(filepath.Join(root, "observed")); err != nil || string(data) != "source\n" {
				t.Fatalf("postinst: %q %v", data, err)
			}
			if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
				t.Fatalf("staging cleanup: %v %v", entries, err)
			}
		})
	}
}
