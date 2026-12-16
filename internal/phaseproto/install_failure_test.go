package phaseproto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 12.3.1 and 12.3.9–10. Exercise the same error twice in a real
// phase. The first must return to the caller. The second must stop the
// build even though the caller tries to ignore the exit status.
func TestPMSInstallFailures(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		helpers := []string{
			"dobin", "doconfd", "dodir", "dodoc", "doenvd", "doexe", "doheader", "doinfo", "doinitd", "doins",
			"dolib.a", "dolib.so", "doman", "dosbin", "dosym", "fowners", "fperms", "keepdir",
			"newbin", "newconfd", "newdoc", "newenvd", "newexe", "newheader", "newinitd", "newins",
			"newlib.a", "newlib.so", "newman", "newsbin", "into", "insinto", "exeinto", "docinto",
		}
		if api != "9" {
			helpers = append(helpers, "domo")
		}
		for _, helper := range helpers {
			t.Run(api+"/"+helper, func(t *testing.T) {
				t.Parallel()
				args := "missing"
				if strings.HasPrefix(helper, "new") {
					args += " target"
				}
				prep := ""
				switch helper {
				case "doman":
					args = "missing.1"
				case "newman":
					args = "missing.1 target.1"
				case "domo":
					args = "missing.mo"
				case "doexe", "newexe":
					prep = "exeinto /usr/bin || die"
				case "dodir", "keepdir", "into", "insinto", "exeinto", "docinto":
					prep = `touch "$ED/block" || die`
					args = "/block/child"
					if helper == "docinto" {
						prep = `docinto / || die
touch "$ED/usr/share/doc/$PF/block" || die`
						args = "block/child"
					}
				case "dosym":
					prep = `touch "$ED/block" || die`
					args = "target /block/link"
				case "fowners":
					args = `"$EUID" /missing`
				case "fperms":
					args = "0644 /missing"
				}
				call := helper + " " + args
				r := stagedBuild(t, api, `src_install() {
	`+prep+`
	nonfatal `+call+`
	case $? in
		0|126|127) die "expected a helper failure" ;;
	esac
	printf recovered > "$T/recovered"
	`+call+` || :
	printf leaked > "$T/continued"
}
pkg_preinst() { printf leaked > "$T/preinst"; }`)
				r.ID, r.Command, r.Phases = "failure", "run_phases", []string{"src_install", "pkg_preinst"}
				r.SaveEnvironment = filepath.Join(r.TempDir, "snapshot")
				events, err := runConstraintWorker(t, r)
				log := eventText(events)
				if err == nil || strings.Count(log, "failed (status") < 2 || len(events) == 0 ||
					events[len(events)-1].ExitCode == nil || *events[len(events)-1].ExitCode == 0 {
					t.Errorf("%s did not abort: %v %q", helper, err, log)
				}
				for _, name := range []string{"continued", "preinst", "snapshot"} {
					if _, err := os.Lstat(filepath.Join(r.TempDir, name)); !os.IsNotExist(err) {
						t.Errorf("%s survived %s: %v", name, helper, err)
					}
				}
				checkBuildFile(t, filepath.Join(r.TempDir, "recovered"), "recovered")
			})
		}
	}
}
