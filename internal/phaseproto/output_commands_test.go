package phaseproto

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/docs/compatibility"
)

// PMS 12.3.5. Check what survives both the shell and the worker protocol.
// A command substitution exposes any accidental use of standard output.
func TestPMSOutput(t *testing.T) {
	const all = `for cmd in einfo einfon elog ewarn eqawarn eerror ebegin eend; do
	[[ $(type -t "$cmd") == function ]] || die "missing $cmd"
done
einfo hi
einfon pre
elog fix
ewarn warning
eqawarn quality
eerror failure
ebegin start
eend 0 hidden || die "success status"`
	classes := []string{"INFO:hi", "LOG:prefix", "WARN:warning", "QA:quality", "ERROR:failure", "INFO:start ...", "INFO:ok"}
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, script string
			want         []string
		}{
			{"phase", all, classes},
			{"global", all, classes},
			{"metadata", all, classes},
			{"ifs", `local IFS=:
einfo a "" 'b c'
einfon one two
elog three four
ebegin do it
eend 17 could not finish
[[ $? == 17 && $IFS == : ]] || die "bad status or separator"`,
				[]string{"INFO:a  b c", "LOG:one twothree four", "INFO:do it ...", "ERROR:could not finish [failed]"}},
			{"escapes", `ewarn 'one\ttwo\nthree\\four'
eqawarn '\123' '\0123' '\x53'
einfo -n
einfo '' ' ' ''`, []string{"WARN:one\ttwo", "WARN:three\\four", `QA:\123 S S`, "INFO:-n", "INFO:   "}},
			{"partial", `einfon 'begin\npart'
einfon 'ial'
einfo ' line'
einfon tail`, []string{"INFO:begin", "INFO:partial line", "INFO:tail"}},
			{"stop", `einfo 'before\cafter' ignored
ewarn ' next'
elog 'done\n\cnever'
einfo finish`, []string{"WARN:before next", "LOG:done", "INFO:finish"}},
			{"nul", `eerror 'a\0b\x00c'`, []string{"ERROR:a\x00b\x00c"}},
			{"decimal", `eend 08 eight
[[ $? == 8 ]] || die "expected 8"
eend 255
[[ $? == 255 ]] || die "expected 255"
eend 00 ignored || die "expected success"`, []string{"ERROR:eight [failed]", "ERROR:[failed]", "INFO:ok"}},
			{"failure", `eend 23 'unfinished\cignored'
[[ $? == 23 ]] || die "status"`, []string{"ERROR:unfinished [failed]"}},
			{"redirect", `{
	local IFS=:
	einfon 'first\t'
	einfo 'line\nsecond' 'part'
	einfo -e
	ewarn 'stop\cignored'
	eerror ' next\0end'
} 2> "$T/messages"`, nil},
			{"diagnostic", `elog "tool: line 42: no match: report"`, []string{"LOG:tool: line 42: no match: report"}},
			{"marker", `einfon '\036ARISE_ELOG|ERROR|'
einfo plain`, []string{"INFO:\036ARISE_ELOG|ERROR|plain"}},
			{"exit", `ewarn 'early\nwarning'
die "fatal source"`, []string{"WARN:early", "WARN:warning"}},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				probe := "probe() {\n" + tc.script + "\n}\n"
				call := `[[ -z $(probe) ]] || die "message on stdout"`
				body := probe + "src_unpack() { " + call + "; }"
				switch tc.name {
				case "global", "metadata":
					body = probe + call + "\nsrc_unpack() { :; }"
				case "exit", "diagnostic":
					body = tc.script + "\nsrc_unpack() { :; }"
				}
				r := phaseStateRequestForEAPI(t, api, body)
				r.ID, r.Command, r.Phase = "output", "run_phase", "src_unpack"
				if tc.name == "metadata" {
					r.Command, r.Phase = "evaluate_metadata", ""
				}
				events, err := runConstraintWorker(t, r)
				if (err != nil) != (tc.name == "exit") {
					t.Fatalf("worker: %v, log %q", err, eventText(events))
				}
				if tc.name == "escapes" {
					t.Run("bash", func(t *testing.T) { checkEchoEscapes(t, api) })
				}
				if tc.name == "redirect" {
					checkBuildFile(t, filepath.Join(r.TempDir, "messages"), "first\tline\nsecond part\n-e\nstop next\x00end\n")
				}
				var got []string
				for _, e := range events {
					switch e.Kind {
					case "elog":
						got = append(got, e.Class+":"+e.Message)
					case "log":
						if tc.name != "exit" || e.Message != "fatal source" {
							t.Errorf("unexpected log %q", e.Message)
						}
					}
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("messages %q, want %q", got, tc.want)
				}
				if tc.name == "exit" && !strings.Contains(eventText(events), "fatal source") {
					t.Error("lost fatal diagnostic")
				}
				if tc.name == "phase" {
					tabletest.Feature(t, api, "Commands can output to stdout?", "No")
					tabletest.Feature(t, api, "Supports eqawarn?", "Yes")
				}
			})
		}
	}
}

// Compare the decoded messages to the running Bash, including NULs and
// trailing newlines. A final marker makes a missing line break observable.
func checkEchoEscapes(t *testing.T, api string) {
	t.Helper()
	r := phaseStateRequestForEAPI(t, api, `src_unpack() {
	local IFS=: escape op
	local -a escapes=(
		'\a' '\b' '\e' '\E' '\f' '\n' '\r' '\t' '\v' '\\' '\c'
		'\0123' '\0' '\x00' '\1' '\123' '\x7f' '\u0062' '\u0000' '\U0000003f'
		'\"' "\\'" '\a\0' 'end\' '\0\0' '\011' '\n\n' '\n\c' '\X' '\t:\n' '\\0' '\b\b\0'
	)
	for escape in "${escapes[@]}"; do
		for op in einfo einfon; do
			"$op" "before${escape}after" "" "final word"
			einfo "<tail>"
			{
				if [[ $op == einfo ]]; then
					builtin echo -e "before${escape}after" "" "final word"
				else
					builtin echo -ne "before${escape}after" "" "final word"
				fi
				builtin echo "<tail>"
			} >> "$T/expected" || die
		done
	done
}`)
	r.ID, r.Command, r.Phase = "echo-trial", "run_phase", "src_unpack"
	events, err := runConstraintWorker(t, r)
	if err != nil {
		t.Fatalf("%v %s", err, eventText(events))
	}
	var out strings.Builder
	for _, event := range events {
		if event.Kind == "elog" && event.Class == "INFO" {
			out.WriteString(event.Message + "\n")
		} else if event.Kind == "log" || event.Kind == "elog" {
			t.Errorf("unexpected %q", event.Message)
		}
	}
	content, err := os.ReadFile(filepath.Join(r.TempDir, "expected"))
	if err != nil {
		t.Fatal(err)
	}
	actual := strings.Split(out.String(), "<tail>\n")
	wanted := strings.Split(string(content), "<tail>\n")
	if len(wanted) != 2*32+1 || len(actual) != len(wanted) {
		t.Fatalf("got %d, expected %d", len(actual), len(wanted))
	}
	for i, line := range wanted {
		if actual[i] != line {
			t.Errorf("case %d: got %q, expected %q", i, actual[i], line)
		}
	}
}

// PMS 12.3.1. Both forms must pass argv and the exit status unchanged.
func TestPMSNonfatalInvocation(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"function", "external", "leading-dash"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				prefix, name := "", "probe-argv"
				if mode != "function" {
					prefix = "command "
				}
				if mode == "leading-dash" {
					name = "-probe-argv"
				}
				r := phaseStateRequestForEAPI(t, api, `src_unpack() {
	local PATH="$T:$PATH"
	`+prefix+`nonfatal `+name+` "" '*' "two words"
	[[ $? == 42 && ! ${PORTAGE_NONFATAL-} ]] || die "changed status or leaked nonfatal"
}`)
				writeBuildFile(t, filepath.Join(r.TempDir, name), `#!/bin/bash
[[ $# == 3 && -z $1 && $2 == '*' && $3 == "two words" ]] || exit 12
exit 42
`, 0755)
				runPhaseStateSequence(t, r, false, "src_unpack")
				if mode == "external" {
					tabletest.Feature(t, api, "nonfatal is both a function and an external command?", "Yes")
				}
			})
		}
	}
}
