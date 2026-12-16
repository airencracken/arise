//go:build live_portage

package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Generate one real configure script, then run each phase in a fresh worker.
// The installed file records Autoconf's expanded paths and the user make option.
func TestLiveGeneratedConfigure(t *testing.T) {
	dir := t.TempDir()
	writeBuildFile(t, filepath.Join(dir, "configure.ac"), `AC_INIT([pms-commands],[1])
AC_CONFIG_FILES([Makefile])
AC_OUTPUT
`, 0644)
	cmd := exec.CommandContext(t.Context(), "autoconf")
	cmd.Dir = dir
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("autoconf %v %s", err, log)
	}
	src, err := os.ReadFile(filepath.Join(dir, "configure"))
	if err != nil {
		t.Fatal(err)
	}
	tuple, err := exec.CommandContext(t.Context(), "gcc", "-dumpmachine").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"native", "prefix", "custom", "exec", "override", "unset"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				options, offset, base, lib := "", "", "/usr", "/usr/lib64"
				switch mode {
				case "prefix":
					offset = "/opt/gentoo"
					base = offset + "/usr"
					lib = base + "/lib64"
				case "custom":
					options = "--prefix=/app"
					base = "/app"
					lib = "/app/lib64"
				case "exec":
					options = "--exec-prefix=/tools --prefix=/app"
					base = "/app"
					lib = "/tools/lib64"
				case "override":
					options = "--prefix=/app --libdir=/lib/special"
					base = "/app"
					lib = "/lib/special"
				case "unset":
					lib = "/usr/lib"
				}
				r := phaseStateRequestForEAPI(t, api, "src_configure() { econf "+options+"; }\nsrc_compile() { emake; }\nsrc_install() { emake install DESTDIR=\"$D\"; }")
				r.EPrefix = offset
				r.Env = map[string]string{
					"CHOST":          strings.TrimSpace(string(tuple)),
					"MAKEOPTS":       "-s\nCONFIG=user",
					"EXPECTED_STAGE": r.ImageDir,
				}
				if mode != "unset" {
					r.Env["ABI"] = "amd64"
					r.Env["LIBDIR_amd64"] = "lib64"
				}
				if err := os.Mkdir(r.SourceDir, 0755); err != nil {
					t.Fatal(err)
				}
				writeBuildFile(t, filepath.Join(r.SourceDir, "configure"), string(src), 0755)
				writeBuildFile(t, filepath.Join(r.SourceDir, "Makefile.in"), `prefix=@prefix@
exec_prefix=@exec_prefix@
libdir=@libdir@
mandir=@mandir@
datarootdir=@datarootdir@
all:
	@printf '%s\n' "$(prefix)" "$(libdir)" "$(mandir)" "$(CONFIG)" > layout
install:
	@test -n "$(DESTDIR)" && test "$(DESTDIR)" = "$$EXPECTED_STAGE" || exit 1
	@mkdir -p "$(DESTDIR)$(libdir)" && cp layout "$(DESTDIR)$(libdir)/layout"
`, 0644)
				runPhaseStateSequence(t, r, true, "src_configure", "src_compile", "src_install")
				checkBuildFile(t, filepath.Join(r.ImageDir, lib, "layout"), base+"\n"+lib+"\n"+offset+"/usr/share/man\nuser\n")
			})
		}
	}
}
