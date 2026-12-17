package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func runPMSWorker(t *testing.T, eapi, source string, failure string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "pkg-1.ebuild")
	if err := os.WriteFile(path, []byte("EAPI="+eapi+"\n"+source+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	req := Request{Protocol: Version, ID: "pms", Command: "run_phase", Phase: "src_compile", EAPI: eapi, Ebuild: path, RootDir: dir}
	events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), req)
	if failure == "" {
		if err != nil {
			t.Fatalf("%v: %v", err, events)
		}
		return
	}
	for _, ev := range events {
		if err != nil && strings.Contains(ev.Message, failure) {
			return
		}
	}
	t.Fatalf("want worker failure containing %q, got %v: %v", failure, err, events)
}

// PMS 12.3.2: a banned helper must abort even when its status is ignored.
func TestPMSBannedCommands(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		banned := []string{"dohard", "dosed", "einstall", "dohtml", "dolib", "libopts"}
		if eapi != "7" {
			banned = append(banned, "useq", "hasv", "hasq")
		}
		if eapi == "9" {
			banned = append(banned, "assert", "domo")
		}
		for _, command := range banned {
			t.Run(eapi+"/"+command, func(t *testing.T) {
				checkFatalCommand(t, eapi, "( "+command+" ) || :", "banned", false)
				tabletest.Feature(t, eapi, command, "Yes")
				if command == "domo" {
					// The historical destination remains in table 12.15 after domo was banned.
					tabletest.Observe(t, eapi, "12.15", "EAPI", "Destination path", "/usr/share/locale", "inactive")
				}
			})
		}
		t.Run(eapi+"/global-substitution", func(t *testing.T) {
			checkFatalCommand(t, eapi, "ignored=$(einstall) || :", "banned", true)
		})
	}
}

func TestPMSUseAndListHelpers(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			runPMSWorker(t, eapi, `
IUSE="ssl test"
src_compile() {
	USE=ssl
	[[ $(usex ssl) == yes && $(usex test) == no ]] || die defaults
	[[ $(usex ssl A B C D) == AC && $(usex test A B C D) == BD ]] || die suffix
	[[ $(usex '!ssl' '' '' abc def) == def ]] || die negative
	[[ $(usev '!test') == test ]] || die inverted
	[[ $(use_enable ssl crypto '') == --enable-crypto= ]] || die empty
	[[ $(use_with ssl '' '') == --with-ssl= ]] || die empty
	[[ $(use_with test other value) == --without-other ]] || die disabled
	[[ $(use_with ssl) == --with-ssl && $(use_with ssl tls val) == --with-tls=val ]] || die arguments
	[[ $(use_enable ssl; printf .) == $'--enable-ssl\n.' ]] || die newline
	[[ $(usex test; printf .) == $'no\n.' ]] || die newline
	[[ $(usev test; printf .) == . ]] || die "disabled usev wrote output"
	if [[ $EAPI == 7 ]]; then
		useq ssl && hasq 'a b' 'a b' c && [[ $(hasv c d c) == c ]] || die legacy
		! hasv missing abc || die missing
	else
		[[ $(usev ssl alt) == alt ]] || die alternative
	fi
}`, "")
			tabletest.Feature(t, eapi, "usex?", "Yes")
			if eapi == "7" {
				tabletest.Feature(t, eapi, "Supports empty third argument?", "Yes")
			} else {
				tabletest.Feature(t, eapi, "usev has optional second argument?", "Yes")
				tabletest.Feature(t, eapi, "use_with and use_enable support empty third argument?", "Yes")
			}
		})
	}
	runPMSWorker(t, "7", "IUSE=ssl\nsrc_compile() { USE=ssl; usev ssl alt; }", "usev")
}

// PMS 12.3.4. Using the same atom in every domain catches cache aliasing.
func TestPMSQueryDomains(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			dir := t.TempDir()
			eb := filepath.Join(dir, "pkg-1.ebuild")
			source := "EAPI=" + eapi + `
src_compile() {
	local atom=dev-libs/example cmd
	for cmd in has_version best_version; do
		"$cmd" -b
		[[ $? == 2 ]] || die "accepted missing atom with $cmd"
		"$cmd" --host-root "$atom"
		[[ $? == 2 ]] || die "accepted removed --host-root with $cmd"
		"$cmd" -r -d "$atom"
		[[ $? == 2 ]] || die "accepted conflicting roots with $cmd"
		"$cmd" -b "$atom" "$atom"
		[[ $? == 2 ]] || die "accepted two atoms with $cmd"
		"$cmd" --invalid "$atom"
		[[ $? == 2 ]] || die "accepted unknown option with $cmd"
	done
	has_version -d "$atom" || die sysroot
	! has_version -r "$atom" || die root
	! has_version "$atom" || die default
	has_version -b "$atom" || die broot
	[[ $(best_version -d "$atom") == dev-libs/example-2 ]] || die depend
	[[ $(best_version -b "$atom") == dev-libs/example-3 ]] || die bdepend
	[[ -z $(best_version "$atom") ]] || die rdepend
	[[ $(best_version -d "$atom"; printf .) == $'dev-libs/example-2\n.' ]] || die newline
	shopt -s nocasematch
	has_version -d "$atom" || die "case folded lower-case provider"
	[[ $(best_version -d "$atom") == dev-libs/example-2 ]] || die "case folded lower-case result"
	has_version -d dev-libs/Example && die "case folded provider"
	[[ $(best_version -d dev-libs/Example) == dev-libs/Example-4 ]] || die "case folded best version"
	has_version -D "$atom"
	[[ $? == 2 ]] || die "accepted upper-case selector"
	[[ $atom == DEV-LIBS/EXAMPLE ]] || die "changed caller shell options"
}`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			req := Request{Protocol: Version, ID: "domains", Command: "run_phase", Phase: "src_compile", EAPI: eapi, Ebuild: eb,
				HasVersion:  map[string]bool{"d\tdev-libs/Example": false, "d\tdev-libs/example": true, "r\tdev-libs/example": false, "b\tdev-libs/example": true},
				BestVersion: map[string]string{"d\tdev-libs/Example": "dev-libs/Example-4", "d\tdev-libs/example": "dev-libs/example-2", "b\tdev-libs/example": "dev-libs/example-3"}}
			events, err := RunBashWorker(t.Context(), req)
			if err != nil {
				t.Fatalf("%v: %v", err, events)
			}
			build := "BDEPEND, IDEPEND"
			if eapi == "7" {
				build = "BDEPEND"
			}
			for option, classes := range map[string]string{"-b": build, "-d": "DEPEND", "-r": "RDEPEND, PDEPEND"} {
				tabletest.Feature(t, eapi, option+"?", "Yes")
				tabletest.Observe(t, eapi, "8.2", "PM query command option", classes, option, "observed")
			}
			tabletest.Feature(t, eapi, "--host-root?", "No")
		})
	}
}

func TestPMSVersionHelpers(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			runPMSWorker(t, eapi, `
src_compile() {
	local PVR=1.2-r3 PV=1.2
	ver_test -gt 1.2-r2 && ver_test -lt 1.2_p || die PVR
	ver_test 1_rc -lt 1 && ver_test 1_alpha -lt 1_beta || die suffix
	ver_test 1_alpha0_pre -eq 1_alpha_pre0 || die chained
	ver_test 1_alpha_p -gt 1_alpha0 || die patch
	ver_test 1.01 -eq 1.010 && ver_test 1.01 -lt 1.1 || die precision
	ver_test 1.0 -lt 1.0.0 && ver_test 1a -gt 1 || die components
	ver_test 01 -eq 1-r0 && ver_test 1-r10 -ge 1-r2 || die revisions
	ver_test 1.99999999999999999999 -lt 1.100000000000000000000 || die overflow
	! ver_test 1_rc -ge 1 && ! ver_test 1.010 -ne 1.01 || die reversed
	[[ $(ver_cut 0-2 +A10.foo!) == +A10 && $(ver_cut 2- +A10.foo!) == 10.foo! ]] || die separators
	[[ $(ver_cut 9- 1.2) == '' && $(ver_cut 3 1.2) == '' ]] || die past
	[[ $(ver_rs 0-3 / +A10.foo!) == /A/10/foo/ && $(ver_rs 0- / A10.foo) == A/10/foo ]] || die substitutions
	[[ $(ver_rs 9- / 1.2) == 1.2 && $(ver_cut 01-02) == 1.2 ]] || die range
	if [[ $EAPI == 9 ]]; then
		local REPLACING_VERSIONS='1_alpha 2.0-r2'
		ver_replacing -lt 1 && ver_replacing -gt 2.0 || die replacing
		REPLACING_VERSIONS=
		! ver_replacing -ge 0 || die empty
	else
		! declare -F ver_replacing >/dev/null || die availability
	fi
}`, "")
			for _, cmd := range []string{"ver_cut?", "ver_rs?", "ver_test?"} {
				tabletest.Feature(t, eapi, cmd, "Yes")
			}
			if eapi == "9" {
				tabletest.Feature(t, eapi, "ver_replacing?", "Yes")
			}
		})
	}
}

// PMS 13.3.2 requires preservation of ordering even for files compressed
// between src_install and merge. Compare against an earlier, uncompressed file.
func TestPMSCompressedMtime(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, tc := range []struct{ tool, suffix string }{{"gzip", ".gz"}, {"xz", ".xz"}, {"bzip2", ".bz2"}, {"zstd", ".zst"}} {
				t.Run(tc.tool, func(t *testing.T) {
					if _, err := exec.LookPath(tc.tool); err != nil {
						t.Skip(err)
					}
					dir := t.TempDir()
					image := filepath.Join(dir, "image")
					eb := filepath.Join(dir, "pkg-1.ebuild")
					src := "EAPI=" + eapi + `
src_install() {
	local doc=$ED/usr/share/doc/pkg-1
	mkdir -p "$doc" || die
	printf '%300s' x > "$doc/guide" || die
	touch -d @1555555555.123456789 "$doc/earlier" || die
	touch -d @1555555555.456789123 "$doc/guide" || die
}
`
					if err := os.WriteFile(eb, []byte(src), 0644); err != nil {
						t.Fatal(err)
					}
					req := Request{Protocol: Version, ID: "mtime", Command: "run_phase", Phase: "src_install", EAPI: eapi, Ebuild: eb, WorkDir: dir, SourceDir: dir, ImageDir: image, Package: PackageIdentity{Category: "cat", PN: "pkg", PV: "1", PR: "r0", P: "pkg-1", PVR: "1", PF: "pkg-1", Slot: "0", Repository: "test"}, Env: map[string]string{"PORTAGE_COMPRESS": tc.tool}}
					if events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), req); err != nil {
						t.Fatalf("%v: %v", err, events)
					}
					stat := func(name string) os.FileInfo {
						t.Helper()
						st, err := os.Stat(filepath.Join(image, "usr/share/doc/pkg-1", name))
						if err != nil {
							t.Fatal(err)
						}
						return st
					}
					before, after := stat("earlier").ModTime(), stat("guide"+tc.suffix).ModTime()
					if after.Unix() != 1555555555 || after.Before(before) || after.Nanosecond() != 0 && after.Nanosecond() != 456789123 {
						t.Fatalf("mtime after compression %v, earlier file %v", after, before)
					}
				})
			}
		})
	}
}

// PMS 12.3.12. Only in_iuse can probe an undeclared flag without an error.
func TestPMSUseQueryDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			runPMSWorker(t, eapi, `
IUSE="+ssl
	-off"
src_compile() {
	in_iuse off && in_iuse ssl || die declared
	in_iuse other && die unknown
	use '!off' || die disabled
	[[ $(use_with '!off' tls) == --with-tls ]] || die inverted
}`, "")
			for _, query := range []string{"use other", "use '!other'", "usex other", "usev other", "use_enable other", "use_with other"} {
				runPMSWorker(t, eapi, "IUSE=ssl\nsrc_compile() { ignored=$("+query+") || :; }", "other is not in IUSE_EFFECTIVE")
			}
			for _, query := range []string{"use_with '!ssl'", "use_enable '!ssl'", "usex ssl a b c d e", "use_with ssl a b c", "use_enable ssl a b c"} {
				runPMSWorker(t, eapi, "IUSE=ssl\nsrc_compile() { "+query+" || :; }", "invalid arguments")
			}
			tabletest.Feature(t, eapi, "Behaviour", "Error")
			tabletest.Feature(t, eapi, "in_iuse?", "Yes")
		})
	}
}
