package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// Exercise a real same-version replacement. The two sequences overlap
// between preinst and postinst, but must never share temporary state.
func TestPMSConnectedVariables(t *testing.T) {
	const body = `
SLOT=0
S=$WORKDIR
start_sequence() {
	sequence=$1
	temp_path=$T
	home_path=$HOME
	child_temp=$(printenv TMPDIR) || die
	[[ $T == /* && $HOME == /* && $child_temp == /* ]] || die "relative path"
	printf '%s\n' "$sequence" > "$T/phase-token" || die
	sh -c 'echo "$1" > "$TMPDIR/tmp-token" && echo "$1" > "$HOME/home-token"' sh "$sequence" || die
}
check_sequence() {
	[[ $sequence == "$1" && $T == "$temp_path" && $HOME == "$home_path" ]] || die "changed paths"
	[[ $(<"$T/phase-token") == "$1" ]] || die "lost T"
	sh -c 'test "$TMPDIR" = "$2" && test "$(cat "$TMPDIR/tmp-token")" = "$1" &&
		test "$(cat "$HOME/home-token")" = "$1"' sh "$1" "$child_temp" || die "lost child state"
}
pkg_setup() { start_sequence install; }
src_unpack() { check_sequence install; }
src_prepare() { check_sequence install; eapply_user; }
src_configure() { check_sequence install; }
src_compile() { check_sequence install; }
src_test() { check_sequence install; }
src_install() {
	check_sequence install
	echo payload > probe || die
	insinto /usr/share
	doins probe
}
record_paths() {
	printf '%s\n' "$T" "$child_temp" "$HOME" >> "$EROOT/observed" || die
}
pkg_preinst() { check_sequence install; record_paths; }
pkg_prerm() { start_sequence remove; record_paths; }
pkg_postrm() { check_sequence remove; record_paths; }
pkg_postinst() { check_sequence install; record_paths; }
`
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			if err := os.WriteFile(eb, []byte("EAPI="+api+"\n"+body), 0644); err != nil {
				t.Fatal(err)
			}
			for _, replace := range []bool{false, true} {
				cfg.AllowLiveReplacement = replace
				if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, "observed"))
			if err != nil {
				t.Fatal(err)
			}
			paths := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			// First install (two hooks), then preinst, prerm, postrm, postinst.
			if len(paths) != 18 {
				t.Fatalf("missing hooks: %q", paths)
			}
			for i, name := range []string{"T", "TMPDIR", "HOME"} {
				if paths[i] != paths[i+3] || paths[i+6] != paths[i+15] || paths[i+9] != paths[i+12] || paths[i+6] == paths[i+9] {
					t.Errorf("%s inconsistent or shared: %q", name, paths)
					continue
				}
				table, value := "11.1", "Partially5"
				if api == "9" {
					table, value = "11.2", "Partially6"
				} else if name != "T" {
					value = "Ditto"
				}
				tabletest.Observe(t, api, table, name, "Consistent?", value, "observed")
			}
		})
	}
}
