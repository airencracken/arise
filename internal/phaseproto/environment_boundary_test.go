package phaseproto

import (
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// Exercise inputs that a portable ebuild cannot control, including injected
// settings, incomplete worker requests and foreign installed environments.
func TestPMSPhaseBoundary(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct{ name, defaults, body string }{
			{"empty-a", "", `
src_prepare() {
	[[ -v A && -z $A ]] || die "missing empty A"
	if [[ $EAPI == 9 ]]; then
		if printenv A >/dev/null; then die "exported A"; fi
	else
		printenv A >/dev/null || die "child A"
	fi
}`},
			{"destinations", "DESTTREE=/forged\nINSDESTTREE=/forged\n", `
src_install() {
	[[ ! -v DESTTREE && ! -v INSDESTTREE ]] || die "profile reset destinations"
}`},
			{"restored", "", `
pkg_prerm() {
	[[ ! -v DESTTREE && ! -v INSDESTTREE ]] || die "snapshot destinations"
}`},
			{"special", "", `
if [[ $EAPI == 9 ]]; then
	if printenv SLOT >/dev/null; then die "SLOT exported"; fi
else
	[[ $(printenv SLOT) == 0 ]] || die "missing SLOT"
fi`},
			{"profile", "PROBE_ORDINARY=\"  first    second  \"\n", `
src_prepare() {
	[[ $(printenv PROBE_ORDINARY) == "  first    second  " ]] || die "profile whitespace"
}`},
			{"group", "ENV_UNSET=\"USE_EXPAND USE_EXPAND_IMPLICIT USE_EXPAND_UNPREFIXED\"\n", `
src_prepare() {
	[[ ! -v USE_EXPAND && ! -v USE_EXPAND_IMPLICIT && ! -v USE_EXPAND_UNPREFIXED ]] || die "group list present"
	local name
	for name in PROBE_CPU PROBE_PLATFORM USE_EXPAND_VALUES_PROBE_CPU; do
		[[ -v $name ]] || die "lost $name"
		if [[ $EAPI == 9 ]]; then
			if printenv "$name" >/dev/null; then die "group leaked $name"; fi
		else
			[[ $(printenv "$name") == "${!name}" ]] || die "missing $name"
		fi
	done
}`},
			{"unset", "ENV_UNSET=\"ac_cv_probe PROBE_PACKAGE_ENV\"\n", `
src_prepare() {
	[[ ! -v ac_cv_probe && ! -v PROBE_PACKAGE_ENV ]] || die "unset not effective"
}`},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				r := configuredPhaseRequest(t, api, "src_unpack() { mkdir -p \"$S\" || die; }\n"+tc.body, tc.defaults, nil)
				if tc.name == "empty-a" {
					delete(r.Env, "A")
				}
				if tc.name == "restored" {
					r.Environment = filepath.Join(r.TempDir, "stored")
					writeBuildFile(t, r.Environment, "EAPI="+api+"\nexport DESTTREE=/stale INSDESTTREE=/stale\n"+tc.body+"\n", 0600)
					runPhaseStateSequence(t, r, true, "pkg_prerm")
					return
				}
				runPhaseStateSequence(t, r, true, "src_unpack", "src_prepare", "src_install")
			})
		}
	}
}

func TestPMSDirectEnvironmentUnset(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			r := phaseStateRequestForEAPI(t, api, `
pkg_setup() {
	[[ ! -v USE_EXPAND && $GROUP_CHECK == active ]] || die "wrong direct shell"
	if [[ $EAPI == 9 ]]; then
		if printenv GROUP_CHECK >/dev/null; then die "direct group leak"; fi
	else
		[[ $(printenv GROUP_CHECK) == active ]] || die "missing direct group"
	fi
}`)
			r.Env = map[string]string{"USE_EXPAND": "GROUP_CHECK", "GROUP_CHECK": "active", "ENV_UNSET": "USE_EXPAND"}
			runPhaseStateSequence(t, r, false, "pkg_setup")
			tabletest.Feature(t, api, "Supports ENV_UNSET?", "Yes")
		})
	}
}
