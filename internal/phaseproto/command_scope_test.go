package phaseproto

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/airencracken/arise/docs/compatibility"
)

// PMS 12.1.1. Exercise real tools inside the phase with a filename which
// would split if either half of the find/xargs pipeline lost its NULs.
func TestPMSSystemCommands(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for name, body := range map[string]string{
			"builtins": `[[ -z $(enable -n) ]] || die "disabled builtin"
				mapfile -t values < <(printf '%s\n' one two)
				[[ ${values[1]} == two ]] || die mapfile`,
			"sed": `[[ $(printf 'test42\n' | sed -r 's/^([a-z]+)([0-9]+)$/\2-\1/') == 42-test ]] || die sed`,
			"patch": `local version
				version=$(patch --version) || die patch
				[[ $version == "GNU patch "* ]] || die "non-GNU patch"
				version=${version#GNU patch }
				ver_test "${version%%$'\n'*}" -ge 2.7 || die "old patch"
				printf 'before\n' > sample || die
				printf '%s\n' '--- a/sample' '+++ b/sample' '@@ -1 +1 @@' '-before' '+after' > change || die
				patch --batch --fuzz=0 -p1 < change || die patch
				[[ $(<sample) == after ]] || die content`,
			"find-xargs": `[[ $(find --version) == *"GNU findutils"* ]] || die "non-GNU find"
				printf 'ok' > 'a b' || die
				[[ $(find . -name 'a b' -print0 | xargs -0 -r printf '<%s>') == '<./a b>' ]] || die find`,
		} {
			t.Run(api+"/"+name, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "src_unpack() {\n"+body+"\n}")
				runPhaseStateSequence(t, r, false, "src_unpack")
				switch name {
				case "find-xargs":
					tabletest.Feature(t, api, "GNU find?", "Yes")
				case "patch":
					tabletest.Feature(t, api, "GNU patch version", "2.7")
				}
			})
		}
	}
}

// PMS 12.3.17. A package can own ordinary names, even when its globals
// are readonly. Exercise both structured and unstructured worker output.
func TestPMSWorkerNamespace(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, names := range []string{"marker payload class message part", "line", "sequence", "s ch code escaped"} {
			t.Run(api+"/"+names, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "readonly "+names+`
src_unpack() {
	einfo 'one "quote"'
	printf 'two\001\n'
}
`)
				r.ID, r.Command, r.Phase = "namespace", "run_phase", "src_unpack"
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				events, err := runWorkerCommand(exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", bashWorker), r)
				if err != nil {
					t.Fatalf("worker failed: %v", err)
				}
				var info, log bool
				for _, e := range events {
					info = info || e.Kind == "elog" && e.Class == "INFO" && e.Message == `one "quote"`
					log = log || e.Kind == "log" && e.Message == "two\x01"
				}
				if !info || !log {
					t.Fatalf("lost worker output: %+v", events)
				}
			})
		}
	}
}

func TestPMSHelperNamespace(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for name, body := range map[string]string{
			"use": `readonly flag flags negate enabled name max
				IUSE=ssl
				src_unpack() {
					USE=ssl
					use ssl && ! use '!ssl' || die use
					[[ $(usev ssl) == ssl && $(use_with ssl) == --with-ssl && $(use_enable ssl) == --enable-ssl ]] || die usev
				}`,
			"list": `readonly needle candidate
				src_unpack() { has b a b && ! has c a b || die has; }`,
			"query": `readonly line domain query answer key
				src_unpack() {
					has_version -b cat/tool || die has_version
					[[ $(best_version -b cat/tool) == cat/tool-1 ]] || die best_version
				}`,
			"status": `readonly status=0 statuses result
				src_unpack() {
					eend 7 "probe"
					[[ $? == 7 ]] || die eend
					nonfatal die -n "probe"
					[[ $? != 0 ]] || die nonfatal
					if [[ $EAPI == 9 ]]; then
						false | true
						pipestatus && die pipestatus
					fi
					:
				}`,
		} {
			t.Run(api+"/"+name, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, body)
				r.HasVersion = map[string]bool{"b\tcat/tool": true}
				r.BestVersion = map[string]string{"b\tcat/tool": "cat/tool-1"}
				runPhaseStateSequence(t, r, false, "src_unpack")
			})
		}
	}
}

func TestPMSVersionNamespace(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for mode, body := range map[string]string{
			"compare": `readonly a=5 b=6 i=2 pattern=impossible order=7 kind=bogus
				ver_test 1.01_alpha03-r2 -eq 1.010_alpha3-r02 || die digits
				ver_test 1_rc -lt 1_p || die suffix`,
			"components": `readonly v c s range max index start end name i
				[[ $(ver_cut 0-3 '+A0_9.rc') == +A0_9 ]] || die cut
				[[ $(ver_rs 1 : 2- / A0.foo!) == A:0/foo/ ]] || die replace`,
			"fields": `readonly la=a lb=z sa sb ra rb ta tb na nb
				ver_test 1a_p2 -gt 1a_p1 || die fields
				ver_test 2-r10 -gt 2-r09 || die rev`,
		} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				runPMSWorker(t, api, "src_compile() { [[ $checked == yes ]] || die unfinished; }\n"+body+"\nchecked=yes", "")
			})
		}
	}
	t.Run("9/replacing", func(t *testing.T) {
		runPMSWorker(t, "9", `readonly op right replacing
src_compile() {
	local REPLACING_VERSIONS='1_alpha 1_p1000'
	ver_replacing -gt 1 || die replaced
}`, "")
	})
}

// Changing the ebuild's matching policy cannot turn a filename into an
// option, or a fatal error into a recoverable one.
func TestPMSLiteralOptions(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api+"/die", func(t *testing.T) {
			checkFatalCommand(t, api, "shopt -s nocasematch; nonfatal die -N || :", "-N", false)
		})
		if api == "9" {
			t.Run(api+"/pipeline", func(t *testing.T) {
				checkFatalCommand(t, api, "shopt -s nocasematch; pipestatus -V", "usage: pipestatus", false)
			})
		}
		for mode, body := range map[string]string{
			"data": `insinto /opt
	doins -R
	[[ $(<"$ED/opt/-R") == content ]] || die data`,
			"doc": `mkdir docs || die
	nonfatal dodoc docs && die "directory accepted without -r"
	dodoc -R
	[[ $(<"$ED/usr/share/doc/$PF/-R") == content ]] || die doc`,
			"link": `dosym -R /opt/link
	[[ $(readlink "$ED/opt/link") == -R ]] || die link`,
			"manual": `printf content > ./-I18N=example.1 || die
	doman -I18N=example.1
	[[ $(<"$ED/usr/share/man/man1/-I18N=example.1") == content ]] || die manual`,
			"quiet": `USE=ssl
	{ use ssl && ! use SSL && has a a && ! has a A; } >"$T/output" 2>&1 || die matching
	[[ ! -s $T/output ]] || die "use or has wrote output"`,
		} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				t.Parallel()
				r := stagedBuild(t, api, `IUSE="ssl SSL"
src_install() {
	shopt -s nocasematch
	printf content > ./-R || die
	`+body+`
	shopt -q nocasematch || die "helper changed shell option"
}`)
				runPhaseStateSequence(t, r, false, "src_install")
			})
		}
	}
}
