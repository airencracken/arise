package phaseproto

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 12.3.12–14. Check stdout and status independently. In particular, an
// empty line is different from a quiet helper. The live comparison reuses
// the same inputs and expectations without loading either reference into Arise.
type helperExample struct {
	call   string
	status int
	stdout string
}

func listExamples() map[string][]helperExample {
	return map[string][]helperExample{
		"literal": {
			{`has ''`, 1, ""},
			{`has '' a '' b`, 0, ""},
			{`has 'a b' a b`, 1, ""},
			{`has 'a b' c 'a b'`, 0, ""},
			{`has 'a*b' axb`, 1, ""},
			{`has '--' '--'`, 0, ""},
			{`has $'x\ny' x y`, 1, ""},
			{`has $'x\ny' $'x\ny'`, 0, ""},
			{`has $'a\001b' a b`, 1, ""},
			{`has b $'a\001b'`, 1, ""},
		},
		"case": {
			{`has foo Foo`, 1, ""},
			{`has Foo foo Foo`, 0, ""},
			{`has 'a[bc]' abc`, 1, ""},
		},
		"use-case": {
			{"use foo", 1, ""},
			{"use Foo", 0, ""},
			{"use '!foo'", 0, ""},
			{"usev foo", 1, ""},
			{"usex foo on off + -", 0, "off-\n"},
			{"use_with '!foo' bar ''", 0, "--with-bar=\n"},
			{"use_enable foo other 123", 0, "--disable-other\n"},
		},
		"use-space": {
			{"use foo", 0, ""},
			{"use Foo", 1, ""},
			{"usev '!Foo'", 0, "Foo\n"},
			{"usex foo '' ''", 0, "\n"},
			{"use_enable foo name ''", 0, "--enable-name=\n"},
			{"use_with foo feature 'a b'", 0, "--with-feature=a b\n"},
		},
	}
}

func versionExamples() map[string][]helperExample {
	return map[string][]helperExample{
		"empty": {
			{"ver_cut 0- ''", 0, "\n"},
			{"ver_rs 0- / ''", 0, "\n"},
			{"ver_cut 0- ___", 0, "\n"},
			{"ver_cut 1- '...'", 0, "\n"},
			{"ver_cut 0 '+A0!'", 0, "\n"},
			{"ver_cut 3- '+A0!'", 0, "\n"},
		},
		"separators": {
			{"ver_cut 0-2 '+A0!'", 0, "+A0\n"},
			{"ver_cut 0-3 '+A0!'", 0, "+A0!\n"},
			{"ver_rs 0- / 'A0'", 0, "A/0\n"},
			{"ver_rs 0- / '+A0!'", 0, "/A/0/\n"},
			{"ver_rs 0- '' 0- : '+A0!'", 0, ":A:0:\n"},
			{"ver_rs 0- '' 0- : 'A0'", 0, "A:0\n"},
			{"ver_rs 0- '_' 1-2 . 'a1+b-c'", 0, "a.1.b_c\n"},
			{"ver_rs 1 : 2 : 'xé1λY'", 0, "x:1:Y\n"},
		},
		"decimal": {
			{"ver_cut 08-09 '1.2.3.4.5.6.7.8.9'", 0, "8.9\n"},
			{"ver_cut 1-999999999999999999999999 'v1!'", 0, "v1!\n"},
			{"ver_rs 999999999999999999999999- / 'v1.2'", 0, "v1.2\n"},
			{"ver_cut 000000000000000000000001 'v1.2'", 0, "v\n"},
		},
		"ordering": {
			{"ver_test 1.000000000000000000000001 -lt 1.01", 0, ""},
			{"ver_test 999999999999999999999999 -gt 99999999999999999999999", 0, ""},
			{"ver_test 1_p999999999999999999999999 -lt 1_p1000000000000000000000000", 0, ""},
			{"ver_test 1.0_rc1_p1-r3 -gt 1.0_rc1_p1-r2", 0, ""},
			{"ver_test 1.0_rc1_p1-r3 -gt 1.0", 1, ""},
			{"ver_test 1.010-r000 -eq 1.01", 0, ""},
		},
	}
}

func exampleSetup(mode string) string {
	switch mode {
	case "case", "use-case":
		return "local IFS=: USE=Foo\nshopt -s nocasematch\n"
	case "use-space":
		return "local IFS=: USE=$'prefix\\tfoo\\nsuffix'\n"
	default:
		return "local IFS=:\n"
	}
}

func exampleScript(mode string, examples []helperExample) (string, string) {
	var script, want strings.Builder
	script.WriteString(exampleSetup(mode))
	for i, ex := range examples {
		fmt.Fprintf(&script, "%s\nprintf '@%%d=%%d\\n' %d \"$?\"\n", ex.call, i)
		fmt.Fprintf(&want, "%s@%d=%d\n", ex.stdout, i, ex.status)
	}
	script.WriteString("[[ $IFS == : ]] || die 'changed IFS'\n")
	if mode == "case" || mode == "use-case" {
		script.WriteString("shopt -q nocasematch || die 'changed nocasematch'\n")
	}
	return script.String(), want.String()
}

func runHelperExamples(t *testing.T, api, mode string, examples []helperExample) {
	t.Helper()
	body, want := exampleScript(mode, examples)
	r := phaseStateRequestForEAPI(t, api, "IUSE='foo Foo prefix suffix'\npkg_setup() {\n"+body+"} > \"$T/out\"")
	runPhaseStateSequence(t, r, false, "pkg_setup")
	got, err := os.ReadFile(filepath.Join(r.TempDir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("calls and statuses: got %q, want %q", got, want)
	}
}

func TestPMSListSemantics(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			t.Run("global", func(t *testing.T) {
				runPMSWorker(t, api, `
[[ $(type -t has) == function ]] || die "has"
has 'a b' x 'a b' || die "global has"
has a 'a b' && die "partial match"
src_compile() { :; }`, "")
			})
			t.Run("use-change", func(t *testing.T) {
				runPMSWorker(t, api, `IUSE="foo Foo other"
src_compile() {
	local IFS=: USE=foo
	shopt -s nocasematch
	use foo && ! use Foo || die "initial flags"
	USE=Foo use Foo || die "temporary USE"
	use foo && ! use Foo || die "restored USE"
	USE=
	! use foo && ! use Foo || die "cleared USE"
	USE="other foo"
	[[ $(usex foo) == yes ]] && use other || die "new flags"
	in_iuse Foo && ! in_iuse Other || die "domain changed"
}`, "")
			})
			for mode, examples := range listExamples() {
				t.Run(mode, func(t *testing.T) { runHelperExamples(t, api, mode, examples) })
			}
		})
	}
}

func TestPMSVersionSemantics(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			t.Run("global", func(t *testing.T) {
				runPMSWorker(t, api, `
for fun in ver_cut ver_rs ver_test; do
	[[ $(type -t "$fun") == function ]] || die "$fun"
done
[[ $(ver_cut 1 1.2) == 1 && $(ver_rs 1 : 1.2) == 1:2 ]] || die "global parts"
ver_test 1.01 -lt 1.1 || die "global version"
if [[ $EAPI == 9 ]]; then
	[[ $(type -t ver_replacing) == function ]] || die "ver_replacing"
fi
src_compile() { :; }`, "")
			})
			for mode, examples := range versionExamples() {
				t.Run(mode, func(t *testing.T) { runHelperExamples(t, api, mode, examples) })
			}
			if api == "9" {
				t.Run("replacing", func(t *testing.T) {
					r := phaseStateRequestForEAPI(t, api, `pkg_setup() {
	local IFS=: REPLACING_VERSIONS='1_alpha 2.0-r2 3'
	ver_replacing -eq 2.0-r2 || die "middle version"
	ver_replacing -gt 2.0-r2 || die "last version"
	! ver_replacing -gt 3 || die "no match"
	[[ $IFS == : ]] || die "changed IFS"
	IFS=
	ver_replacing -lt 1 || die "empty IFS"
	REPLACING_VERSIONS=
	! ver_replacing -ge 0 || die "empty list"
}`)
					runPhaseStateSequence(t, r, false, "pkg_setup")
				})
			}
		})
	}
}
