package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
				runPMSWorker(t, eapi, "src_compile() { ( "+command+" ) || :; }", "banned")
			})
		}
		t.Run(eapi+"/global-substitution", func(t *testing.T) {
			runPMSWorker(t, eapi, "ignored=$(einstall) || :\nsrc_compile() { :; }", "banned")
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
	if [[ $EAPI == 7 ]]; then
		useq ssl && hasq 'a b' 'a b' c && [[ $(hasv c d c) == c ]] || die legacy
		! hasv missing abc || die missing
	else
		[[ $(usev ssl alt) == alt ]] || die alternative
	fi
}`, "")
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
	local atom=dev-libs/example
	has_version -d "$atom" || die sysroot
	! has_version -r "$atom" || die root
	! has_version "$atom" || die default
	has_version -b "$atom" || die broot
	[[ $(best_version -d "$atom") == dev-libs/example-2 ]] || die depend
	[[ $(best_version -b "$atom") == dev-libs/example-3 ]] || die bdepend
	[[ -z $(best_version "$atom") ]] || die rdepend
}`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			req := Request{Protocol: Version, ID: "domains", Command: "run_phase", Phase: "src_compile", EAPI: eapi, Ebuild: eb,
				HasVersion:  map[string]bool{"d\tdev-libs/example": true, "r\tdev-libs/example": false, "b\tdev-libs/example": true},
				BestVersion: map[string]string{"d\tdev-libs/example": "dev-libs/example-2", "b\tdev-libs/example": "dev-libs/example-3"}}
			events, err := RunBashWorker(t.Context(), req)
			if err != nil {
				t.Fatalf("%v: %v", err, events)
			}
		})
	}
}
