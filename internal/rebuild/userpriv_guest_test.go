//go:build linux && pms_guest

package rebuild

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

// PMS 7 §8.2.8 and current §7.3.6. Compare real and effective credentials
// inside the phase. Only run in the disposable guest with its own account.
func TestPMSGuestUserpriv(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("run as root in the disposable Gentoo guest")
	}
	builder, err := user.Lookup("portage")
	if err != nil || builder.Uid == "0" {
		t.Fatalf("need an unprivileged portage account: %v", err)
	}
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"ordinary", "restricted"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				dir, err := os.MkdirTemp("/var/tmp", "arise-userpriv-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.RemoveAll(dir); err != nil {
						t.Error(err)
					}
				})
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
				work := filepath.Join(dir, "work")
				if err := os.Mkdir(work, 0755); err != nil {
					t.Fatal(err)
				}
				ebuild := filepath.Join(dir, "probe-1.ebuild")
				const restrict = "keep? ( userpriv )"
				body := "EAPI=" + api + "\nIUSE=keep\nRESTRICT=\"" + restrict + "\"\n" + `src_unpack() {
	printf '%s %s\n' "$UID" "$EUID" > "$WORKDIR/credentials" || die
}`
				if err := os.WriteFile(ebuild, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				request := phaseproto.Request{Protocol: phaseproto.Version, ID: "userpriv", Command: "run_phase",
					Phase: "src_unpack", EAPI: api, Ebuild: ebuild}
				keep := mode == "restricted"
				request, err = phaseproto.ApplyPackagePolicy(request, phaseproto.PackagePolicy{
					WorkDir: work, HomeDir: filepath.Join(work, "home"), TempDir: filepath.Join(work, "temp"),
					Repositories: []portage.RepoEntry{{Name: "gentoo", Location: dir}}, Repository: "gentoo",
					Configuration: &portage.Config{MakeConf: map[string]string{"FEATURES": "userpriv sandbox usersandbox"}},
					Restrict:      restrict, Use: map[string]bool{"keep": keep},
				})
				if err != nil {
					t.Fatal(err)
				}
				request = applyPortageLifecyclePolicy(request, request.Phase)
				events, err := phaseproto.RunBashWorkerWithOptions(t.Context(), request, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage})
				if err != nil {
					t.Fatalf("unpack: %.500v, %.500v", err, events)
				}
				want := builder.Uid
				if keep {
					want = "0"
				}
				data, err := os.ReadFile(filepath.Join(work, "credentials"))
				if err != nil || strings.TrimSpace(string(data)) != want+" "+want {
					t.Fatalf("got %q (%v), want uid and euid %s", data, err, want)
				}
				t.Logf("src_unpack UID and EUID %s", want)
			})
		}
	}
}

// TestPMSGuestPhaseAccess probes PMS 9.1 with userpriv and the sandbox
// enabled. The protected files belong to the guest, never the host.
func TestPMSGuestPhaseAccess(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("run as root in the disposable Gentoo guest")
	}
	for _, api := range []string{"7", "8", "9"} {
		for _, phase := range []string{"pkg_setup", "pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm", "pkg_config"} {
			t.Run(api+"/"+phase, func(t *testing.T) {
				dir := t.TempDir()
				work, root, image := filepath.Join(dir, "work"), filepath.Join(dir, "root"), filepath.Join(dir, "image")
				for _, path := range []string{work, root, image, filepath.Join(work, "temp"), filepath.Join(work, "home")} {
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				}
				paths := []string{filepath.Join(root, "protected")}
				if phase == "pkg_preinst" {
					paths = append(paths, filepath.Join(image, "protected"))
				}
				if phase == "pkg_setup" {
					paths = append(paths, filepath.Join(dir, "outside"))
				}
				for _, path := range paths {
					if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				ebuild := filepath.Join(dir, "probe-1.ebuild")
				body := "EAPI=" + api + "\n" + phase + `() {
	[[ $UID == 0 && $EUID == 0 ]] || die "lost privilege"
	local dest
	local -a paths=( "$ROOT/protected" )
	case $EBUILD_PHASE_FUNC in
		pkg_preinst) paths+=( "$D/protected" ) ;;
		pkg_setup) paths+=( "$WORKDIR/../outside" ) ;;
	esac
	for dest in "${paths[@]}"; do
		[[ $(<"$dest") == initial ]] || die "read $dest"
		printf '%s' "$EBUILD_PHASE_FUNC" > "$dest" || die "write $dest"
	done
}`
				if err := os.WriteFile(ebuild, []byte(body), 0644); err != nil {
					t.Fatal(err)
				}
				request, err := phaseproto.ApplyPackagePolicy(phaseproto.Request{Protocol: phaseproto.Version, ID: "access", Command: "run_phase", Phase: phase, EAPI: api, Ebuild: ebuild}, phaseproto.PackagePolicy{
					WorkDir: work, RootDir: root, ImageDir: image, HomeDir: filepath.Join(work, "home"), TempDir: filepath.Join(work, "temp"),
					Repositories: []portage.RepoEntry{{Name: "gentoo", Location: dir}}, Repository: "gentoo",
					Configuration: &portage.Config{MakeConf: map[string]string{"FEATURES": "userpriv sandbox usersandbox"}},
				})
				if err != nil {
					t.Fatal(err)
				}
				request = applyPortageLifecyclePolicy(request, phase)
				events, err := phaseproto.RunBashWorkerWithOptions(t.Context(), request, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage})
				if err != nil {
					t.Fatalf("%s: %v, %.500v", phase, err, events)
				}
				for _, path := range paths {
					if data, err := os.ReadFile(path); err != nil || string(data) != phase {
						t.Fatalf("%s: %q (%v)", path, data, err)
					}
				}
				t.Logf("%s UID and EUID 0, %d protected files updated", phase, len(paths))
			})
		}
	}
}
