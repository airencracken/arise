package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func TestPMSImplicitIUSE(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			setLifecycleProfile(t, &cfg, eapi, `USE_EXPAND="CPU VIDEO_CARDS"
USE_EXPAND_IMPLICIT="CPU ARCH KERNEL"
USE_EXPAND_UNPREFIXED="ARCH KERNEL"
USE_EXPAND_VALUES_ARCH="amd64 arm64"
USE_EXPAND_VALUES_CPU="a b"
USE_EXPAND_VALUES_KERNEL="linux bsd"
IUSE_IMPLICIT="prefix"
KERNEL="bsd"
VIDEO_CARDS="absent off"
USE="unrelated cpu_b"
CFLAGS="inherited"
ENV_UNSET="CFLAGS"`)
			cfg.Arch = "amd64"
			cfg.UseFlags = map[string]bool{"prefix": true, "cpu_a": true, "amd64": true, "declared": true, "linux": true, "video_cards_test": true, "off": false, "video_cards_off": false}
			cfg.SelectedIUSE = "+declared -off video_cards_test video_cards_off"
			if err := os.WriteFile(filepath.Join(cfg.RepoDir, "eclass", "display.eclass"), []byte("IUSE=\"video_cards_test video_cards_off\"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			source := "EAPI=" + eapi + "\n" + `SLOT=0
IUSE="+declared -off"
inherit display
REQUIRED_USE="declared !off amd64 !arm64 cpu_a !cpu_b prefix"
S="${WORKDIR}"
check_groups() {
	local name
	[[ $USE_EXPAND == "CPU VIDEO_CARDS" && $USE_EXPAND_UNPREFIXED == "ARCH KERNEL" ]] ||
		die "lost group lists $USE_EXPAND/$USE_EXPAND_UNPREFIXED in $EBUILD_PHASE"
	[[ $USE_EXPAND_IMPLICIT == "CPU ARCH KERNEL" && $USE_EXPAND_VALUES_CPU == "a b" ]] ||
		die "lost implicit groups $USE_EXPAND_IMPLICIT/$USE_EXPAND_VALUES_CPU"
	for name in USE_EXPAND USE_EXPAND_UNPREFIXED USE_EXPAND_IMPLICIT USE_EXPAND_VALUES_CPU; do
		if [[ $EAPI == 9 ]]; then
			if printenv "$name" >/dev/null; then die "exported $name"; fi
		else
			[[ $(printenv "$name") == "${!name}" ]] || die "missing export $name"
		fi
	done
	[[ $KERNEL == linux && $VIDEO_CARDS == test ]] || die "unexpected group values $KERNEL/$VIDEO_CARDS"
	use linux && use video_cards_test || die "missing selected flag"
	use bsd && die "disabled unprefixed flag"
	use video_cards_off && die "disabled eclass flag"
	in_iuse video_cards_absent && die "undeclared expansion"
	[[ ! ${IUSE_EFFECTIVE+x} && ! ${IUSE_REFERENCEABLE+x} ]] || die "conceptual variable exposed"
}
src_install() {
	check_groups
	[[ ! ${GZIP+x} && ! ${CFLAGS+x} ]] || die "inherited forbidden setting"
	export OLD_SETTING=previous
	export SSH_SUPPORTED_FORMATS="first second"
	XDG_DATA_LAYOUT=tree
	for flag in declared off amd64 arm64 cpu_a cpu_b prefix;do
		in_iuse "$flag" || die "missing $flag"
	done
	in_iuse cpu_other && die "unknown flag"
	use cpu_b && die "disabled flag enabled"
	in_iuse unrelated && die "unrelated in domain"
	[[ " $USE " == *" unrelated "* ]] && die "unrelated flag leaked"
	[[ $CPU == a ]] || die "bad CPU: $CPU"
	if [[ $EAPI == 9 ]]; then
		[[ ${CPU@a} != *x* ]] || die "CPU escaped into child environment"
	else
		[[ ${CPU@a} == *x* ]] || die "CPU unexported"
	fi
	use prefix || die "lost prefix"
	:
}
pkg_prerm() {
	check_groups
	use cpu_b && die "new profile enabled a disabled flag"
	in_iuse unrelated && die "unrelated in domain"
	[[ " $USE " == *" unrelated "* ]] && die "new USE leaked into removal"
	use cpu_a || die "lost installed USE"
	[[ $CPU == a ]] || die "lost installed group"
	if [[ $EAPI == 9 ]]; then
		[[ ${CPU@a} != *x* ]] || die "removal exported CPU"
	else
		[[ ${CPU@a} == *x* ]] || die "removal failed to export CPU"
	fi
	[[ $OLD_SETTING == previous ]] || die "lost ebuild variable"
	[[ $(printenv SSH_SUPPORTED_FORMATS) == "first second" && $XDG_DATA_LAYOUT == tree ]] || die "lost installed package state"
	bash -c '[[ $OLD_SETTING == previous ]]' || die "lost export attribute"
	in_iuse cpu_b || die "lost installed implicit flag"
	in_iuse cpu_new && die "used new profile for old installation"
	export REMOVE_STATE="saved $PVR"
}
pkg_postrm() {
	[[ $(printenv REMOVE_STATE) == "saved $PVR" ]] || die "lost prerm export"
	check_groups
}
`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
			for file, want := range map[string]string{
				"DEFINED_PHASES": "install prerm postrm",
				"IUSE_EFFECTIVE": "amd64 arm64 bsd cpu_a cpu_b declared linux off prefix video_cards_off video_cards_test",
				"IUSE":           "+declared -off video_cards_test video_cards_off",
				"USE":            "amd64 cpu_a declared linux prefix video_cards_test",
			} {
				got, err := os.ReadFile(filepath.Join(db, file))
				if err != nil || strings.TrimSpace(string(got)) != want {
					t.Errorf("%s=%q %v, want %q", file, got, err, want)
				}
			}
			// Load a different profile before the old package's removal hooks.
			setLifecycleProfile(t, &cfg, eapi, `USE_EXPAND="CPU NEW_GROUP"
USE_EXPAND_IMPLICIT="CPU"
USE_EXPAND_VALUES_CPU="a new"
USE_EXPAND_VALUES_KERNEL="bsd"
ENV_UNSET="CFLAGS OLD_SETTING"`)
			life, err := OpenInstalledLifecycle(db, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			if err := life.Run(t.Context(), "pkg_prerm"); err != nil {
				t.Fatal(err)
			}
			if err := life.Run(t.Context(), "pkg_postrm"); err != nil {
				t.Fatal(err)
			}
			tabletest.Feature(t, eapi, "Supports profile-defined IUSE injection?", "Yes")
		})
	}
}
