package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPMSPhaseDirectories(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			r := phaseStateRequestForEAPI(t, api, `
check_dir() {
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
		})
	}
}
