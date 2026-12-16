package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An unguarded eclass can appear indirectly and then directly. Both calls
// contribute metadata, and the final export wins even after a phase restart.
const repeatBase = `TRACE+=a
RDEPEND="cat/base"
EXPORT_FUNCTIONS src_compile
_base-1.0_src_compile() { printf 'base\n' > "$T/compiled" || die; }
`

const repeatOuter = `inherit _base-1.0
TRACE+=b
RDEPEND="cat/outer"
outer_src_compile() { die 'stale alias'; }
outer_src_install() { printf '%s|%s|%s\n' "$#" "$1" "$2" > "$T/installed" || die; }
EXPORT_FUNCTIONS src_compile src_install
`

const repeatBuild = `SLOT=0
LICENSE=MIT
TRACE=
inherit outer _base-1.0
DESCRIPTION="order-$TRACE"
RDEPEND="cat/local"
src_unpack() { mkdir -p "$S" || die; }
src_install() { outer_src_install "one two" ""; }
`

func exportRequest(t *testing.T, api, build string, files map[string]string) Request {
	t.Helper()
	r := phaseStateRequestForEAPI(t, api, build)
	dir := t.TempDir()
	r.EclassDirs = []string{dir}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name+".eclass"), []byte(body+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	r.ID, r.Command = "exports", "evaluate_metadata"
	return r
}

func TestPMSEclassExports(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			files := map[string]string{"_base-1.0": repeatBase, "outer": repeatOuter}
			t.Run("metadata", func(t *testing.T) {
				events, err := runConstraintWorker(t, exportRequest(t, api, repeatBuild, files))
				if err != nil {
					t.Fatal(err)
				}
				got := map[string]string{}
				for _, ev := range events {
					if ev.Kind == "metadata" {
						got[ev.Class] = strings.Join(strings.Fields(ev.Message), " ")
					}
				}
				for key, want := range map[string]string{
					"INHERITED": "_base-1.0 outer", "DESCRIPTION": "order-aba",
					"RDEPEND":        "cat/local cat/base cat/outer cat/base",
					"DEFINED_PHASES": "src_unpack src_compile src_install",
				} {
					if got[key] != want {
						t.Errorf("%s = %q, want %q", key, got[key], want)
					}
				}
			})
			for _, mode := range []string{"batch", "split"} {
				t.Run(mode, func(t *testing.T) {
					r := exportRequest(t, api, repeatBuild, files)
					runPhaseStateSequence(t, r, mode == "split", "src_unpack", "src_compile", "src_install")
					for file, want := range map[string]string{"compiled": "base\n", "installed": "2|one two|\n"} {
						if data, err := os.ReadFile(filepath.Join(r.TempDir, file)); err != nil || string(data) != want {
							t.Errorf("%s = %q, want %q (%v)", file, data, want, err)
						}
					}
				})
			}
			for _, tc := range []struct{ name, build, eclass, want string }{
				{"outside", "EXPORT_FUNCTIONS src_compile", "", "outside eclass"},
				{"unknown", "inherit bad", "bad_src_fiction() { :; }\nEXPORT_FUNCTIONS src_fiction", "src_fiction"},
				{"missing", "inherit bad", "EXPORT_FUNCTIONS pkg_postrm", "bad_pkg_postrm"},
				{"empty", "inherit", "", "inherit requires"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					// A later successful assignment must not hide a sourcing error.
					r := exportRequest(t, api, tc.build+"\nSLOT=0", map[string]string{"bad": tc.eclass + "\nIUSE=ok"})
					events, err := runConstraintWorker(t, r)
					var logs strings.Builder
					for _, ev := range events {
						if ev.Kind == "log" {
							logs.WriteString(ev.Message)
						}
						if ev.Kind == "metadata" {
							t.Fatalf("published invalid metadata: %+v", ev)
						}
					}
					if err == nil || !strings.Contains(logs.String(), tc.want) {
						t.Fatalf("expected %q, got %v %q", tc.want, err, logs.String())
					}
				})
			}
		})
	}
}
