package phaseproto

import (
	"context"
	"os/exec"
	"testing"
	"time"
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
			"patch": `printf 'before\n' > sample || die
				printf '%s\n' '--- a/sample' '+++ b/sample' '@@ -1 +1 @@' '-before' '+after' > change || die
				patch --batch --fuzz=0 -p1 < change || die patch
				[[ $(<sample) == after ]] || die content`,
			"find-xargs": `printf 'ok' > 'a b' || die
				[[ $(find . -name 'a b' -print0 | xargs -0 -r printf '<%s>') == '<./a b>' ]] || die find`,
		} {
			t.Run(api+"/"+name, func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "src_unpack() {\n"+body+"\n}")
				runPhaseStateSequence(t, r, false, "src_unpack")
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
