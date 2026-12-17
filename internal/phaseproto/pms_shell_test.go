package phaseproto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// Start the worker with a restrictive inherited mask without changing the
// test process's umask. Global scope, batched phases and resumed phases each
// need their own initial shell settings (PMS chapter 6).
func TestPMSShell(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi+"/version", func(t *testing.T) {
			// Probe the interpreter selected by PATH independently of the worker.
			// The alternate-shell runner also tries every newer EAPI on it.
			out, err := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", `printf '%s' "$BASH_VERSION"`).Output()
			if err != nil {
				t.Fatal(err)
			}
			var major, minor int
			if _, err := fmt.Sscanf(string(out), "%d.%d", &major, &minor); err != nil {
				t.Fatal(err)
			}
			minimum := map[string][2]int{"7": {4, 2}, "8": {5, 0}, "9": {5, 3}}[eapi]
			if major < minimum[0] || major == minimum[0] && minor < minimum[1] {
				message := fmt.Sprintf("EAPI %s requires Bash %d.%d or newer", eapi, minimum[0], minimum[1])
				runPMSWorker(t, eapi, "die sourced_on_old_bash", message)
				return
			}
			runPMSWorker(t, eapi, "src_compile() { :; }", "")
		})
		t.Run(eapi+"/glob", func(t *testing.T) {
			runPMSWorker(t, eapi, "files=( ./no-such-arise-source-* )\nsrc_compile() { :; }", "no match")
			runPMSWorker(t, eapi, "einfon before\nfiles=( ./no-such-arise-source-* )\nsrc_compile() { :; }", "no match")
		})
		t.Run(eapi+"/compat", func(t *testing.T) {
			level := map[string]string{"7": "4.2", "8": "5.0", "9": "5.3"}[eapi]
			runPMSWorker(t, eapi, strings.ReplaceAll(`
[[ ${BASH_COMPAT-} == LEVEL ]] || die "global compatibility"
shopt -q failglob || die "global failglob"
src_compile() {
	[[ $BASH_COMPAT == LEVEL ]] || die "phase compatibility"
	shopt -q failglob && die "phase failglob"
	bash --noprofile --norc -c '[[ ! ${BASH_COMPAT+x} ]]' || die "exported compatibility"
	local -a missing=( ./no-such-arise-source-* )
	[[ ${missing[0]} == './no-such-arise-source-*' ]] || die "phase glob"
}
`, "LEVEL", level), "")
			tabletest.Feature(t, eapi, "Bash version", level)
			tabletest.Feature(t, eapi, "failglob in global scope?", "Yes")
		})
		t.Run(eapi+"/umask", func(t *testing.T) {
			dir := t.TempDir()
			eb := filepath.Join(dir, "pkg-1.ebuild")
			source := "EAPI=" + eapi + "\n" + `
initial=$(umask)
src_prepare() {
	[[ $initial == 0022 && $(umask) == 0022 ]] || die "inherited umask $initial"
	umask 077
}
src_configure() {
	[[ $(umask) == 0022 ]] || die "leaked prepare mask"
	umask 027
}
src_compile() {
	[[ $(umask) == 0022 ]] || die "leaked saved mask"
	: > built
}
`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(dir, "state")
			req := Request{Protocol: Version, ID: "pms-mask", Command: "run_phases", Phases: []string{"src_prepare", "src_configure"}, EAPI: eapi, Ebuild: eb, SourceDir: dir, WorkDir: dir, TempDir: dir, SaveEnvironment: state}
			run := func() {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", "umask 077 || exit 1\n"+bashWorker)
				if events, err := runWorkerCommand(cmd, req); err != nil {
					t.Fatalf("%v: %v", err, events)
				}
			}
			run()
			req.Command, req.Phase, req.Phases, req.Environment, req.SaveEnvironment = "run_phase", "src_compile", nil, state, ""
			run()
			info, err := os.Stat(filepath.Join(dir, "built"))
			if err != nil || info.Mode().Perm() != 0644 {
				t.Fatalf("unexpected mode %v: %v", info, err)
			}
		})
	}
}

// PMS 9.1.5. EAPI 7 permits patch options in PATCHES. In EAPIs 8 and 9
// even a leading dash is part of the filename. Exercise real patch and dodoc.
func TestPMSDefaultPrepare(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			work, image := t.TempDir(), t.TempDir()
			write := func(name, value string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(work, name), []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			filename, patch, target := "-two words.patch", "'-two words.patch'", "a/file"
			if eapi == "7" {
				filename, patch, target = "two words.patch", "-p0 'two words.patch'", "file"
			}
			write(filename, "--- "+target+"\n+++ "+target+"\n@@ -1 +1 @@\n-old\n+new\n")
			write("file", "old\n")
			write("read me", "text")
			write("page.html", "html")
			write("pkg-1.ebuild", "EAPI="+eapi+"\nPF=pkg-1\nPATCHES=( "+patch+" )\nDOCS=( 'read me' )\nHTML_DOCS='*.html'\n")
			req := Request{Protocol: Version, ID: "prepare", Command: "run_phases", Phases: []string{"src_prepare", "src_install"}, EAPI: eapi, Ebuild: filepath.Join(work, "pkg-1.ebuild"), SourceDir: work, WorkDir: work, TempDir: t.TempDir(), ImageDir: image}
			if events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), req); err != nil {
				t.Fatalf("%v: %v", err, events)
			}
			doc := filepath.Join(image, "usr/share/doc/pkg-1")
			for name, want := range map[string]string{filepath.Join(work, "file"): "new\n", filepath.Join(doc, "read me"): "text", filepath.Join(doc, "html/page.html"): "html"} {
				if got, err := os.ReadFile(name); err != nil || string(got) != want {
					t.Errorf("%s: %q, %v", name, got, err)
				}
			}
			format := "8"
			if eapi == "7" {
				format = "6"
			}
			tabletest.Format(t, eapi, 4, format)
			tabletest.Feature(t, eapi, "Supports src_prepare?", "Yes")
		})
	}
}
