package rebuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestPMSImplicitIUSE(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			cfg.PortageConfig = &portage.Config{
				UseExpand: []string{"CPU"}, UseExpandImplicit: []string{"CPU", "ARCH"},
				MakeConf: map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "prefix", "USE_EXPAND_UNPREFIXED": "ARCH", "USE_EXPAND_VALUES_ARCH": "amd64 arm64", "USE_EXPAND_VALUES_CPU": "a b", "USE": "unrelated cpu_b"},
			}
			cfg.PortageConfig.MakeConf["CFLAGS"] = "inherited"
			cfg.PortageConfig.MakeConf["ENV_UNSET"] = "CFLAGS"
			cfg.Arch = "amd64"
			cfg.UseFlags = map[string]bool{"prefix": true, "cpu_a": true, "amd64": true, "declared": true}
			cfg.SelectedIUSE = "+declared -off"
			source := "EAPI=" + eapi + "\n" + `SLOT=0
IUSE="+declared -off"
REQUIRED_USE="declared !off amd64 !arm64 cpu_a !cpu_b prefix"
S="${WORKDIR}"
src_install() {
	[[ ! ${GZIP+x} && ! ${CFLAGS+x} ]] || die "inherited forbidden setting"
	export OLD_SETTING=previous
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
	bash -c '[[ $OLD_SETTING == previous ]]' || die "lost export attribute"
	in_iuse cpu_b || die "lost installed implicit flag"
	in_iuse cpu_new && die "used new profile for old installation"
	:
}
`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(cfg.VdbDir, "app-misc/probe-1")
			for file, want := range map[string]string{"DEFINED_PHASES": "install prerm", "IUSE_EFFECTIVE": "amd64 arm64 cpu_a cpu_b declared off prefix", "IUSE": "+declared -off", "USE": "amd64 cpu_a declared prefix"} {
				got, err := os.ReadFile(filepath.Join(db, file))
				if err != nil || strings.TrimSpace(string(got)) != want {
					t.Errorf("%s=%q %v, want %q", file, got, err, want)
				}
			}
			cfg.PortageConfig.MakeConf["USE_EXPAND_VALUES_CPU"] = "a new"
			// PMS 11.2 preserves package state across install and uninstall.
			cfg.PortageConfig.MakeConf["ENV_UNSET"] = "CFLAGS OLD_SETTING"
			life, err := OpenInstalledLifecycle(db, &cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer life.Close()
			if err := life.Run(t.Context(), "pkg_prerm"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
