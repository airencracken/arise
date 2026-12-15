package resolve

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
)

// Exercise acceptance and reduction separately from the normative matcher
// tests. Running one interpreter keeps the full Cartesian product inexpensive.
func TestPortageUseDependencyAgreement(t *testing.T) {
	python, err := exec.LookPath("python3.14")
	if err != nil || exec.CommandContext(t.Context(), python, "-I", "-B", "-c", "import portage.dep").Run() != nil {
		t.Skip("installed Portage Python unavailable")
	}
	var forms []string
	for _, suffix := range []string{"", "(+)", "(-)"} {
		x := "x" + suffix
		forms = append(forms, x, "-"+x, x+"?", "!"+x+"?", x+"=", "!"+x+"=")
	}
	var input strings.Builder
	var queries, answers []string
	for _, eapi := range []string{"7", "8", "9"} {
		for _, first := range forms {
			for _, second := range append([]string{""}, forms...) {
				raw := "dev/lib[" + strings.TrimSuffix(first+","+second, ",") + "]"
				a, err := atom.ParsePackageAtom(raw)
				for _, enabled := range []bool{false, true} {
					query := fmt.Sprintf("%s %t %s", eapi, enabled, raw)
					queries = append(queries, query)
					fmt.Fprintln(&input, query)
					answer := "invalid"
					if err == nil {
						answer = resolveUseDependencies(a, map[string]bool{"x": enabled}).String()
					}
					answers = append(answers, answer)
				}
			}
		}
	}
	const reference = `
import sys
from portage.dep import Atom
from portage.exception import InvalidAtom
for line in sys.stdin:
    eapi, enabled, raw = line.split()
    try:
        a = Atom(raw, eapi=eapi)
    except InvalidAtom:
        print("invalid")
    else:
        print(a.evaluate_conditionals(["x"] if enabled == "true" else []))
`
	cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", reference)
	cmd.Stdin = strings.NewReader(input.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Portage: %v: %.500s", err, out)
	}
	expected := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(expected) != len(answers) {
		t.Fatalf("Portage returned %d answers for %d queries", len(expected), len(answers))
	}
	for i, want := range expected {
		if answers[i] != want {
			t.Fatalf("%s: got %q, Portage returned %q", queries[i], answers[i], want)
		}
	}
	t.Logf("%d USE dependency comparisons", len(answers))
}

func TestPortageRequiredUseAgreement(t *testing.T) {
	python, err := exec.LookPath("python3.14")
	if err != nil || exec.CommandContext(t.Context(), python, "-I", "-B", "-c", "import portage.dep").Run() != nil {
		t.Skip("installed Portage Python unavailable")
	}
	var input strings.Builder
	var answers []bool
	for _, eapi := range []string{"7", "8", "9"} {
		for _, op := range []string{"||", "^^", "??"} {
			for _, body := range []string{"x? ( a ) b", "!x? ( !a ) b", "x? ( a b ) y? ( !a )", "x? ( a ) !y? ( b ) !b", "x? ( y? ( a ) ) b", "x? ( || ( a b ) ) !y? ( a )"} {
				expr := op + " ( " + body + " )"
				for mask := 0; mask < 16; mask++ {
					use := make(map[string]bool)
					var flags string
					for i, f := range []string{"a", "b", "x", "y"} {
						if mask&(1<<i) != 0 {
							flags += f
							use[f] = true
						}
					}
					fmt.Fprintf(&input, "%s:%s:%s\n", eapi, flags, expr)
					answers = append(answers, CheckRequiredUse(expr, use) == nil)
				}
			}
		}
	}
	const reference = `
import sys
from portage.dep import check_required_use
for line in sys.stdin:
    eapi, flags, expr = line.rstrip().split(":")
    print(int(bool(check_required_use(expr, set(flags), "abxy".__contains__, eapi=eapi))))
`
	cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", reference)
	cmd.Stdin = strings.NewReader(input.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Portage: %v: %.500s", err, out)
	}
	expected := strings.Fields(string(out))
	if len(expected) != len(answers) {
		t.Fatalf("Portage returned %d answers for %d queries", len(expected), len(answers))
	}
	for i, want := range expected {
		if want != "0" && want != "1" || answers[i] != (want == "1") {
			t.Fatalf("%s: got %t, Portage returned %q", strings.Split(input.String(), "\n")[i], answers[i], want)
		}
	}
	t.Logf("%d REQUIRED_USE comparisons", len(answers))
}
