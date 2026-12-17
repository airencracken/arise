package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

func TestPMSPhaseDirectories(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			r := phaseStateRequestForEAPI(t, api, `
check_dir() {
	local phase
	for phase in pkg_nofetch src_unpack src_prepare src_configure src_compile src_test src_install; do
		declare -F "default_$phase" >/dev/null || die "missing default_$phase"
	done
	if [[ $EAPI != 7 ]]; then
		[[ $PWD != "$WORKDIR" && $PWD != "$T" && $PWD != "$S" ]] || die "not dedicated"
		[[ -z $(find . -mindepth 1 -print -quit) ]] || die "initial directory not empty"
		: > leftover || :
	fi
}
pkg_pretend() { check_dir; }
pkg_setup() { check_dir; }
src_unpack() { declare -F default_src_unpack >/dev/null || die "missing default_src_unpack"; [[ $PWD == "$WORKDIR" ]] || die "unpack outside WORKDIR"; mkdir -p "$S" || die; }
src_prepare() { [[ $PWD == "$S" ]] || die prepare; default; }
src_configure() { [[ $PWD == "$S" ]] || die configure; default_src_configure; }
src_compile() { [[ $PWD == "$S" ]] || die compile; default; }
src_test() { [[ $PWD == "$S" ]] || die test; default_src_test; }
src_install() { [[ $PWD == "$S" ]] || die install; default; }
pkg_preinst() { check_dir; }
pkg_postinst() { check_dir; }
pkg_prerm() { check_dir; }
pkg_postrm() { check_dir; }
pkg_nofetch() { check_dir; default_pkg_nofetch; }
pkg_config() { check_dir; }
pkg_info() { check_dir; }
`)
			runPhaseStateSequence(t, r, false, "pkg_pretend", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_test", "src_install", "pkg_preinst", "pkg_postinst", "pkg_config", "pkg_info", "pkg_prerm", "pkg_postrm", "pkg_nofetch")
			// Neither optional hook has an explicit default implementation.
			r = phaseStateRequestForEAPI(t, api, "")
			runPhaseStateSequence(t, r, false, "pkg_info", "pkg_config")
			last := "src_test, src_install"
			if api == "7" {
				last = "src_install, src_test"
			} else {
				tabletest.Feature(t, api, "Initial working directory?", "Empty")
			}
			tabletest.Feature(t, api, "Supports default_ functions in phases", "pkg_nofetch, src_unpack, src_prepare, src_configure, src_compile, "+last)
			tabletest.Feature(t, api, "default?", "Yes")
			tabletest.Feature(t, api, "Supports pkg_pretend?", "Yes")
			tabletest.Feature(t, api, "Supports pkg_info on non-installed packages?", "Yes")
			// Run the system-only hooks above without provisioning dependencies.
			hooks := "pkg_pretend, pkg_info, pkg_nofetch"
			if api == "7" {
				hooks = "pkg_pretend, pkg_setup, pkg_info, pkg_nofetch"
			}
			tabletest.Observe(t, api, "8.1", hooks, "Satisfied dependency classes", "None (ebuilds can rely only on the packages in the system set)", "observed")
		})
		t.Run(api+"/fallback", func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				source string
				ok     bool
			}{
				{"src_install() { :; }", true}, // later functions do not require S yet
				{"A=source.tar", false},
				{"src_prepare() { :; }", false},
				{"src_compile() { :; }", false},
			} {
				r := phaseStateRequestForEAPI(t, api, tc.source)
				r.ID, r.Command, r.Phase = "fallback", "run_phase", "src_compile"
				events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), r)
				if (err == nil) != tc.ok {
					t.Errorf("%q: %v, %+v", tc.source, err, events)
				}
			}
			tabletest.Feature(t, api, "Fallback to WORKDIR permitted?", "Conditional error")
		})
	}
}

func TestPMSUserPatchLocation(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			r := phaseStateRequestForEAPI(t, api, `
src_unpack() {
	mkdir -p "$S/source dir" || die
	echo old > "$S/file"
	echo old > "$S/source dir/file"
}
src_prepare() {
	cd "source dir" || die
	eapply_user
	eapply_user
	[[ $(<file) == new && $(<../file) == old ]] || die "user patches applied in wrong directory"
}
`)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "user.patch"), []byte("--- a/file\n+++ b/file\n@@ -1 +1 @@\n-old\n+new\n"), 0644); err != nil {
				t.Fatal(err)
			}
			r.UserPatchDirs = []string{dir}
			runPhaseStateSequence(t, r, true, "src_unpack", "src_prepare")
			tabletest.Feature(t, api, "eapply_user?", "Yes")
		})
	}
}

func TestPMSPatchDirectory(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			r := phaseStateRequestForEAPI(t, api, `S=$WORKDIR
src_prepare() {
	mkdir patches || die
	echo old > file
	echo ignored > patches/.ignored.patch
	echo ignored > patches/other.txt
	printf '%s\n' '--- a/file' '+++ b/file' '@@ -1 +1 @@' -old +first > patches/a.patch
	printf '%s\n' '--- a/file' '+++ b/file' '@@ -1 +1 @@' -first +second > next
	ln -s ../next patches/b.diff || die
	eapply patches
	[[ $(<file) == second ]] || die "wrong directory order"
	echo invalid > broken.patch
	nonfatal eapply broken.patch
	[[ $? == 2 ]] || die "lost patch status"
	eapply_user
}`)
			runPhaseStateSequence(t, r, false, "src_prepare")
			tabletest.Feature(t, api, "eapply?", "Yes")
		})
	}
}

// PMS 9.1.8. A check rule with an unsatisfied prerequisite is a broken
// test, not permission to choose a different target.
func TestPMSDefaultTestTarget(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			const alternative = "test:\n\t@echo test > ran\n"
			for _, tc := range []struct {
				name, makefile, result string
				failed                 bool
			}{
				{"none", "all:\n\t@echo unexpected > ran\n", "", false},
				{"fallback", alternative, "test\n", false},
				{"prefer", "check:\n\t@echo check > ran\n" + alternative, "check\n", false},
				{"failed", "check:\n\t@false\n" + alternative, "", true},
				{"prerequisite", "check: missing-data\n" + alternative, "", true},
				{"broken fallback", "test: missing-data\n", "", true},
				// GNU make executes recursive commands even during a dry run.
				// A missing inner target must not hide a broken outer recipe.
				{"recursive check", "check:\n\t$(MAKE) -f /dev/null check\n" + alternative, "", true},
				{"recursive test", "test:\n\t$(MAKE) -f /dev/null test\n", "", true},
			} {
				r := phaseStateRequestForEAPI(t, api, "S=$WORKDIR")
				if err := os.WriteFile(filepath.Join(r.WorkDir, "GNUmakefile"), []byte(tc.makefile), 0644); err != nil {
					t.Fatal(err)
				}
				r.Command, r.ID, r.Phase = "run_phase", "targets", "src_test"
				events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), r)
				if (err != nil) != tc.failed {
					t.Errorf("%s: err=%v events=%+v", tc.name, err, events)
				}
				got, err := os.ReadFile(filepath.Join(r.WorkDir, "ran"))
				if string(got) != tc.result || tc.result == "" && !os.IsNotExist(err) {
					t.Errorf("%s: target wrote %q (%v)", tc.name, got, err)
				}
			}
			r := phaseStateRequestForEAPI(t, api, "S=$WORKDIR")
			r.Env = map[string]string{"MAKEOPTS": "-j3"}
			writeBuildFile(t, filepath.Join(r.WorkDir, "GNUmakefile"), "check:\n\t@case ' $(MAKEFLAGS) ' in *' -j3 '*) exit 0;; *) exit 1;; esac\n", 0644)
			runPhaseStateSequence(t, r, false, "src_test")
			tabletest.Feature(t, api, "Supports parallel tests?", "Yes")
		})
	}
}

// PMS 12.3.7. After a nonfatal error the tree may already be partially
// patched. A second call must neither replay a patch nor retry the failure.
func TestPMSPatchFailure(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"direct", "user", "recover", "empty"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				body := "eapply_user || :"
				switch mode {
				case "direct":
					body = `echo broken > bad.patch
	eapply bad.patch || :`
				case "recover":
					body = `nonfatal eapply_user
	[[ $? == 2 ]] || die "lost patch status"
	nonfatal eapply_user || die "retried failed patch"
	eapply_user || die "third call"`
				case "empty":
					body = `eapply_user && eapply_user || die "no patches"`
				}
				r := phaseStateRequestForEAPI(t, api, `S=$WORKDIR
patch() {
	printf 'attempt\n' >> "$T/attempts" || die
	command patch "$@"
}
src_prepare() {
	`+body+`
	printf done > "$T/continued" || die
}`)
				if mode != "direct" {
					r.UserPatchDirs = []string{dir}
					if mode != "empty" {
						writeBuildFile(t, filepath.Join(dir, "bad.patch"), "invalid patch\n", 0644)
					}
				}
				r.ID, r.Command, r.Phase = "patch", "run_phase", "src_prepare"
				events, err := runConstraintWorker(t, r)
				fatal := mode == "direct" || mode == "user"
				if (err != nil) != fatal || fatal && !strings.Contains(eventText(events), "failed to apply") {
					t.Fatalf("unexpected patch result: %v, %s", err, eventText(events))
				}
				if mode == "empty" {
					if _, err := os.Stat(filepath.Join(r.TempDir, "attempts")); !os.IsNotExist(err) {
						t.Errorf("ran patch without inputs: %v", err)
					}
				} else {
					checkBuildFile(t, filepath.Join(r.TempDir, "attempts"), "attempt\n")
				}
				marker := filepath.Join(r.TempDir, "continued")
				if fatal {
					if _, err := os.Stat(marker); !os.IsNotExist(err) {
						t.Errorf("continued after fatal error: %v", err)
					}
				} else {
					checkBuildFile(t, marker, "done")
				}
			})
		}
	}
}

// Algorithm 12.1 separates option parsing errors from patch process failures.
// Observe the argument vector, input order, and exact point execution stops.
func TestPMSPatchOperands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct{ name, invoke, diagnostic, want string }{
			{"separator", "eapply -p 2 -- -file patches", "", "2:first\n2:a\n2:b\n"},
			{"ordinary", "eapply -p2 patches tail", "", "1:a\n1:b\n1:tail\n"},
			{"mixed", "eapply tail -p2", "options must precede", ""},
			{"none", "eapply -p 2 --", "no patch operands", ""},
			{"empty", "eapply empty", "patch directory is empty", ""},
			{"stop", "nonfatal eapply -p2 patches tail\n\t[[ $? == 19 ]] || die 'status'", "", "1:a\n"},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				r := phaseStateRequestForEAPI(t, api, `S=$WORKDIR
patch() {
	[[ $1 == -p1 && $2 == -f && $3 == -g0 && $4 == --no-backup-if-mismatch ]] || die 'defaults'
	shift 4
	[[ ( $# == 2 && $1 == -p && $2 == 2 ) || ( $# == 1 && $1 == -p2 ) ]] || die 'options'
	local input
	read -r input || die 'no data'
	printf '%s:%s\n' "$#" "$input" >> "$T/log" || die
	if [[ $MODE == stop && $input == a ]]; then return 19; fi
	return 0
}
src_prepare() {
	mkdir patches empty || die
	echo first > ./-file
	echo tail > tail
	echo a > patches/a.patch
	echo b > patches/b.diff
	echo unused > empty/other
	`+tc.invoke+`
	touch "$T/continued" || die
}`)
				r.Env = map[string]string{"MODE": tc.name}
				r.ID, r.Command, r.Phase = "operands", "run_phase", "src_prepare"
				events, err := runConstraintWorker(t, r)
				failed := tc.diagnostic != ""
				if (err != nil) != failed || !strings.Contains(eventText(events), tc.diagnostic) {
					t.Fatalf("patch result %v, %s", err, eventText(events))
				}
				if _, err := os.Stat(filepath.Join(r.TempDir, "continued")); failed && !os.IsNotExist(err) || !failed && err != nil {
					t.Fatalf("unexpected phase continuation, stat error %v", err)
				}
				log := filepath.Join(r.TempDir, "log")
				if failed {
					if _, err := os.Stat(log); !os.IsNotExist(err) {
						t.Fatalf("patch called on invalid arguments: %v", err)
					}
				} else {
					checkBuildFile(t, log, tc.want)
				}
			})
		}
	}
}
