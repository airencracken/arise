package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/rebuild"
)

// Exercise PMS 8.1 with distinct host, target sysroot and runtime VDBs.
// A cross-built DEPEND provides data. Only the host tools are executable.
func TestPMSBuildAvailability(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			repo, root, prefix := filepath.Join(base, "repo"), filepath.Join(base, "root"), "/opt/test prefix"
			eroot := filepath.Join(root, prefix)
			cfg := rebuild.RebuildConfig{
				RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
				RootDir: root, EPrefix: prefix, BrootDir: filepath.Join(base, "build host"), SysrootDir: filepath.Join(base, "target"),
				VdbDir: filepath.Join(eroot, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"),
				DistfilesDir: filepath.Join(base, "distfiles"), PhaseProtocol: true, PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
				UseFlags: map[string]bool{"test": true}, PortageConfig: &portage.Config{MakeConf: map[string]string{"FEATURES": "test"}},
			}
			for _, dir := range []string{cfg.WorkDirBase, cfg.DistfilesDir, cfg.PhaseLogDir, cfg.JournalDir, filepath.Join(repo, "eclass")} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			write := func(name, text string, mode os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(text), mode); err != nil {
					t.Fatal(err)
				}
			}
			install := func(dir, name string) {
				t.Helper()
				for field, text := range map[string]string{"EAPI": api, "SLOT": "0", "IUSE": "", "USE": "", "CONTENTS": "", "repository": "test"} {
					write(filepath.Join(dir, "var/db/pkg/app-misc", name+"-1", field), text+"\n", 0644)
				}
			}
			sysroot := cfg.SysrootDir
			if api == "7" {
				sysroot = filepath.Join(sysroot, prefix)
			}
			install(sysroot, "headers")
			write(filepath.Join(sysroot, "usr/include/provider.h"), "target\n", 0644)
			install(eroot, "runtime")
			install(cfg.BrootDir, "builder")
			write(filepath.Join(cfg.BrootDir, "usr/bin/builder"), "#!/bin/sh\necho \"build-$1\"\n", 0755)
			extra := ""
			want := "unpack prepare configure compile test install"
			if api != "7" {
				install(cfg.BrootDir, "installer")
				write(filepath.Join(cfg.BrootDir, "usr/bin/installer"), "#!/bin/sh\necho \"install-$1\"\n", 0755)
				extra = "IDEPEND=app-misc/installer\npkg_setup() { check_build; }\n"
				want = "setup " + want
			}
			body := "EAPI=" + api + "\n" + extra + `
SLOT=0
KEYWORDS=amd64
IUSE=test
BDEPEND=app-misc/builder
DEPEND=app-misc/headers
RDEPEND=app-misc/runtime
check_build() {
	has_version -b app-misc/builder || die "host builder missing"
	has_version -d app-misc/headers || die "target headers missing"
	if has_version -r app-misc/headers || has_version -d app-misc/builder; then die "mixed roots"; fi
	[[ $(<"${ESYSROOT}/usr/include/provider.h") == target ]] || die "wrong headers"
	[[ $("${BROOT}/usr/bin/builder" "$EBUILD_PHASE") == "build-$EBUILD_PHASE" ]] || die "builder unusable"
	echo "$EBUILD_PHASE" >> "$T/observed" || die
}
src_unpack() { check_build; mkdir -p "$S" || die; }
src_prepare() { check_build; default; }
src_configure() { check_build; }
src_compile() { check_build; }
src_test() { check_build; }
src_install() { check_build; insinto /usr/share/client; doins "$T/observed"; }
check_install() {
	has_version -r app-misc/runtime || die "missing runtime"
	if [[ $EAPI != 7 ]]; then
		has_version -b app-misc/installer || die "missing installer"
		[[ $("${BROOT}/usr/bin/installer" "$EBUILD_PHASE") == "install-$EBUILD_PHASE" ]] || die "installer unusable"
	fi
	echo "$EBUILD_PHASE" >> "$EROOT/installed-phases" || die
}
pkg_preinst() { check_install; }
pkg_postinst() { check_install; }
pkg_config() {
	has_version -r app-misc/runtime || die "missing runtime during config"
	echo "$EBUILD_PHASE" >> "$EROOT/installed-phases" || die
}
check_remove() {
	has_version -r app-misc/runtime || die "missing runtime during removal"
	if [[ $EAPI != 7 ]] && has_version -b app-misc/installer; then
		[[ $("${BROOT}/usr/bin/installer" "$EBUILD_PHASE") == "install-$EBUILD_PHASE" ]] || die "wrong installer"
	fi
	echo "$EBUILD_PHASE" >> "$EROOT/installed-phases" || die
}
pkg_prerm() { check_remove; }
pkg_postrm() { check_remove; }
`
			write(filepath.Join(repo, "app-misc/client/client-1.ebuild"), body, 0644)
			if err := rebuild.RebuildPackage(t.Context(), "app-misc/client-1", &cfg); err != nil {
				t.Fatal(err)
			}
			check := func(file, phases string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(eroot, file))
				if err != nil || strings.Join(strings.Fields(string(got)), " ") != phases {
					t.Fatalf("%s: want %s, got %q (%v)", file, phases, got, err)
				}
			}
			check("usr/share/client/observed", want)
			life, err := rebuild.OpenInstalledLifecycle(filepath.Join(cfg.VdbDir, "app-misc/client-1"), &cfg)
			if err != nil {
				t.Fatal(err)
			}
			err = life.Run(t.Context(), "pkg_config")
			life.Close()
			if err != nil {
				t.Fatal(err)
			}
			cfg.AllowLiveUpgrade = true
			write(filepath.Join(repo, "app-misc/client/client-2.ebuild"), "EAPI="+api+"\nSLOT=0\nKEYWORDS=amd64\nS=$WORKDIR\nsrc_install() { :; }\n", 0644)
			if err := rebuild.RebuildPackage(t.Context(), "app-misc/client-2", &cfg); err != nil {
				t.Fatal(err)
			}
			check("installed-phases", "preinst postinst config prerm postrm")
		})
	}
}
