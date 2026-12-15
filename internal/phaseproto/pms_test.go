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
