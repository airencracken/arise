package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 12.3.1, 12.3.8 and 12.3.9. Exercise actual exec lookups, including
// across restored state and in a child that cannot see Bash functions.
func TestPMSExternalCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"batch", "split"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, `
src_unpack() {
	mkdir -p "$S" || die
	printf 'all:\n\t@printf "%%s" "$(VALUE)" > result\n' > "$S/Makefile"
	printf payload > "$S/file with spaces"
}
src_compile() {
	[[ $(type -t emake) == file && $(type -t nonfatal) == function && -x $(type -P nonfatal) ]] || die "external build commands"
	printf 'VALUE=two words\0' | xargs -0 emake || die "external emake"
	[[ $(<result) == "two words" ]] || die "emake lost argument"
}
src_install() {
	local tool
	for tool in dobin doconfd dodir dodoc doenvd doexe doheader doinfo doinitd doins dolib.a dolib.so doman dosbin dosym fowners fperms keepdir newbin newconfd newdoc newenvd newexe newheader newinitd newins newlib.a newlib.so newman newsbin; do
		[[ $(type -t "$tool") == file && -x $(type -P "$tool") ]] || die "not external: $tool"
	done
	[[ $EAPI == 9 || $(type -t domo) == file ]] || die "external domo"
	command nonfatal bash -c 'exit 23'
	[[ $? == 23 ]] || die "external nonfatal lost status"
	nonfatal doman -i18n=nl && die "missing manual"
	nonfatal dodoc -r && die "missing document"
	if [[ $EAPI == 9 ]]; then
		! printenv ED || die "ED leaked"
		! printenv PF || die "PF leaked"
	fi
	insinto "/usr/share/a 'quoted' dir"
	insopts -m 0640
	printf 'file with spaces\0' | xargs -0 doins || die "external doins"
	printf 'stdin data' | command newins - copied || die "newins stdin"
	insopts -m0600
	printf 'file with spaces\0' | xargs -0 -I@ newins @ private || die "newins"
	docinto examples
	printf 'file with spaces\0' | xargs -0 dodoc || die "dodoc"
	printf 'var/lib/example\0' | xargs -0 keepdir || die "keepdir"
	printf 'absent\0' | xargs -0 nonfatal doins && die "ignored failure"
	nonfatal xargs -0 doins < <(printf 'absent\0') && die "ignored nonfatal"
	:
}
`)
				runPhaseStateSequence(t, r, mode == "split", "src_unpack", "src_compile", "src_install")
				for path, want := range map[string]string{
					"usr/share/a 'quoted' dir/file with spaces":             "payload",
					"usr/share/a 'quoted' dir/copied":                       "stdin data",
					"usr/share/a 'quoted' dir/private":                      "payload",
					"usr/share/doc/state-probe-1/examples/file with spaces": "payload",
					"var/lib/example/.keep_app-misc_state-probe-0":          "",
				} {
					full := filepath.Join(r.ImageDir, path)
					data, err := os.ReadFile(full)
					if err != nil || string(data) != want {
						t.Errorf("%q: %q, %v", path, data, err)
						continue
					}
					if strings.Contains(path, "quoted") {
						mode := os.FileMode(0640)
						if strings.HasSuffix(path, "private") {
							mode = 0600
						}
						if info, err := os.Stat(full); err != nil || info.Mode().Perm() != mode {
							t.Errorf("%s: got %v, %v", path, info, err)
						}
					}
				}
				if mode == "split" {
					data, err := os.ReadFile(filepath.Join(r.TempDir, "phase.environment"))
					if err != nil || strings.Contains(string(data), ".arise-commands.") {
						t.Errorf("worker path in snapshot or unreadable: %v", err)
					}
				}
			})
		}
		t.Run(api+"/fatal", func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `S=$WORKDIR
src_install() { printf 'absent\0' | xargs -0 doins; :; }`)
			r.ID, r.Command, r.Phase = "external", "run_phase", "src_install"
			r.SaveEnvironment = filepath.Join(r.TempDir, "state")
			if events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), r); err == nil {
				t.Fatalf("ignored failed xargs helper: %+v", events)
			}
			if _, err := os.Stat(r.SaveEnvironment); !os.IsNotExist(err) {
				t.Fatalf("saved failed phase: %v", err)
			}
		})
	}
}
