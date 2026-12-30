package misc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestCommandCompletion(t *testing.T) {
	completion, err := filepath.Abs("arise-completion.bash")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		words []string
		want  []string
	}{
		{name: "dashboard", words: []string{"arise", "tu"}, want: []string{"tui"}},
		{name: "system set", words: []string{"arise", "sets", "@sys"}, want: []string{"@system"}},
		{name: "bug search", words: []string{"arise", "bug"}, want: []string{"bugs", "bug-report"}},
		{name: "bug comments", words: []string{"arise", "bugs", "--co"}, want: []string{"--comments"}},
		{name: "bug dashboard", words: []string{"arise", "bugs", "--tu"}, want: []string{"--tui"}},
		{name: "bug dashboard excludes JSON", words: []string{"arise", "bugs", "--tui", "--js"}},
		{name: "bug search after failure", words: []string{"arise", "--check-b"}, want: []string{"--check-bugs"}},
		{name: "slot view", words: []string{"arise", "slots", "--tu"}, want: []string{"--tui"}},
		{name: "binary plan", words: []string{"arise", "audit", "plan", "--tu"}, want: []string{"--tui"}},
		{name: "exclude repository", words: []string{"arise", "overlays", "--wi"}, want: []string{"--without"}},
		{name: "overlay browser", words: []string{"arise", "overl"}, want: []string{"overlays"}},
		{name: "command paths", words: []string{"arise", "commands", "--pa"}, want: []string{"--package"}},
		{name: "library records", words: []string{"arise", "libraries", "--js"}, want: []string{"--json"}},
		{name: "flag costs", words: []string{"arise", "explore", "--co"}, want: []string{"--cost"}},
		{name: "keyword previews", words: []string{"arise", "explore", "--key"}, want: []string{"--keywords", "--keyword"}},
		{name: "compare drafts", words: []string{"arise", "draft", "comp"}, want: []string{"compare"}},
		{name: "avoid build", words: []string{"arise", "solve", "--av"}, want: []string{"--avoid"}},
		{name: "keep feature", words: []string{"arise", "solve", "--keep-"}, want: []string{"--keep-use"}},
		{name: "trace paths", words: []string{"arise", "why", "--tr"}, want: []string{"--trace"}},
		{name: "build insight options", words: []string{"arise", "history", "insights", "--bin"}, want: []string{"--binhost", "--binaries"}},
		{name: "pending fixes", words: []string{"arise", "draft", "preview", "desktop", "--fi"}, want: []string{"--fixes"}},
		{name: "cleanup retention", words: []string{"arise", "depclean", "--ke"}, want: []string{"--keep"}},
		{name: "conflict previews", words: []string{"arise", "explore", "--fix"}, want: []string{"--fixes"}},
		{name: "plain preview", words: []string{"arise", "explore", "--pl"}, want: []string{"--plain"}},
		{name: "rescue browser", words: []string{"arise", "rescue", "--tu"}, want: []string{"--tui"}},
		{name: "overlay options", words: []string{"arise", "overlays", "--tu"}, want: []string{"--tui"}},
		{name: "news reader", words: []string{"arise", "news", "--tu"}, want: []string{"--tui"}},
		{name: "graph formats", words: []string{"arise", "depclean", "--graph", ""}, want: []string{"dot", "mermaid"}},
		{name: "retention", words: []string{"arise", "recover", "prune-sets", "c"}, want: []string{"configured"}},
		{name: "pin", words: []string{"arise", "recover", "pi"}, want: []string{"pin-set"}},
		{name: "command", words: []string{"arise", "mai"}, want: []string{"maintain"}},
		{name: "unmerge alias", words: []string{"arise", "unm"}, want: []string{"unmerge"}},
		{name: "remove alias", words: []string{"arise", "remo"}, want: []string{"remove"}},
		{name: "state", words: []string{"arise", "state", "ins"}, want: []string{"installed", "installed-cpv"}},
		{name: "local ebuild", words: []string{"arise", "query", "--ebuild", "--l"}, want: []string{"--local"}},
		{name: "target", words: []string{"arise", "maintain", ""}, want: []string{"world", "moveinst", "merges", "resume", "vdb"}},
		{name: "vdb", words: []string{"arise", "maintain", "vdb", "--from"}, want: []string{"--from-vdb", "--from-repo"}},
		{name: "purge", words: []string{"arise", "maintain", "merges", "--p"}, want: []string{"--purge"}},
		{name: "VDB diagnosis", words: []string{"arise", "doctor", "v"}, want: []string{"vdb"}},
		{name: "mode", words: []string{"arise", "maintain", "world", "--"}, want: []string{"--check", "--fix"}},
		{name: "filtered mode", words: []string{"arise", "maintain", "world", "--f"}, want: []string{"--fix"}},
		{name: "perl cleaner command", words: []string{"arise", "perl-c"}, want: []string{"perl-cleaner"}},
		{name: "perl cleaner modes", words: []string{"arise", "perl-cleaner", "--all"}, want: []string{"--allmodules", "--all"}},
		{name: "python cleaner command", words: []string{"arise", "python-c"}, want: []string{"python-cleaner"}},
		{name: "python cleaner modes", words: []string{"arise", "python-cleaner", "--"}, want: []string{"--check", "--pretend", "--fix", "--resume", "--probe", "--remove-unavailable"}},
		{name: "installed inspection modes", words: []string{"arise", "installed", "--o"}, want: []string{"--owner"}},
		{name: "query visible mode", words: []string{"arise", "query", "--best"}, want: []string{"--best-visible"}},
		{name: "info repository modes", words: []string{"arise", "info", "--repo"}, want: []string{"--repositories", "--repo-path", "--repository-config"}},
		{name: "inspect command", words: []string{"arise", "inspe"}, want: []string{"inspect"}},
		{name: "inspect modes", words: []string{"arise", "inspect", "--"}, want: []string{"--json", "--strict", "--locked", "--target-kernel="}},
		{name: "news read all", words: []string{"arise", "news", "read", "a"}, want: []string{"all"}},
		{name: "doctor modes", words: []string{"arise", "doctor", "package"}, want: []string{"package-use", "package-policy"}},
		{name: "health summary", words: []string{"arise", "doctor", "hea"}, want: []string{"health"}},
		{name: "installed dependencies", words: []string{"arise", "doctor", "d"}, want: []string{"deps"}},
		{name: "dependency simulation", words: []string{"arise", "doctor", "deps", "--w"}, want: []string{"--without"}},
		{name: "simulation modes", words: []string{"arise", "simulate", "--"}, want: []string{"--remove", "--enable-use", "--disable-use"}},
		{name: "solver constraints", words: []string{"arise", "solve", "--no"}, want: []string{"--no-removals", "--no-downgrades"}},
		{name: "plan diff modes", words: []string{"arise", "plan-diff", "--"}, want: []string{"--json"}},
		{name: "profile commands", words: []string{"arise", "profile", ""}, want: []string{"show", "list", "diff", "why", "plan", "--help"}},
		{name: "history command", words: []string{"arise", "hist"}, want: []string{"history"}},
		{name: "world audit", words: []string{"arise", "audit", "w"}, want: []string{"world"}},
		{name: "world ranking", words: []string{"arise", "audit", "world", "--sort", ""}, want: []string{"time", "indirect", "deps", "size", "compile", "rebuild", "review"}},
		{name: "hosted binaries", words: []string{"arise", "audit", "binary", "--binhost", ""}, want: []string{"configured"}},
		{name: "history modes", words: []string{"arise", "history", ""}, want: []string{"list", "current", "insights", "stats", "incomplete", "transactions", "changes"}},
		{name: "history current", words: []string{"arise", "history", "current", "--"}, want: []string{"--tui", "--details", "--within", "--log", "--json", "--help"}},
		{name: "history monitor", words: []string{"arise", "history", "--t"}, want: []string{"--tui"}},
		{name: "monitor options", words: []string{"arise", "history", "--tui", "--"}, want: []string{"--within", "--log", "--help"}},
		{name: "history current window", words: []string{"arise", "history", "-c", "--within", "1"}, want: []string{"15m", "1h"}},
		{name: "news plan", words: []string{"arise", "news", "plan", "--"}, want: []string{"--item", "--since", "--export", "--json", "--help"}},
		{name: "history changes options", words: []string{"arise", "history", "changes", "--"}, want: []string{"--json", "--help"}},
		{name: "rescue history", words: []string{"arise", "rescue", "hist"}, want: []string{"history"}},
		{name: "rescue history options", words: []string{"arise", "rescue", "history", "--"}, want: []string{"--fetch", "--commits", "--timeout", "--effort", "--help"}},
		{name: "retained data", words: []string{"arise", "clean", ""}, want: []string{"distfiles", "binpkgs", "builds", "failed-builds", "journals", "cache", "git", "all"}},
		{name: "clean git", words: []string{"arise", "clean", "g"}, want: []string{"git"}},
		{name: "clean git options", words: []string{"arise", "clean", "git", "--"}, want: []string{"--pretend", "--apply", "--json", "--help"}},
		{name: "transaction filters", words: []string{"arise", "history", "transactions", "--"}, want: []string{"--log", "--since", "--until", "--limit", "--utc", "--json", "--help"}},
		{name: "history kind", words: []string{"arise", "history", "list", "--kind", ""}, want: []string{"all", "merge", "unmerge", "sync"}},
		{name: "output preferences", words: []string{"arise", "config", "show", "output."}, want: []string{"output.color", "output.progress"}},
		{name: "install preferences", words: []string{"arise", "config", "show", "install."}, want: []string{"install.show-estimates", "install.smart-jobs"}},
		{name: "editor preferences", words: []string{"arise", "config", "show", "dispatch-conf."}, want: []string{"dispatch-conf.editor", "dispatch-conf.merge-tool"}},
		{name: "effort preference", words: []string{"arise", "config", "show", "rescue."}, want: []string{"rescue.effort"}},
		{name: "effort choices", words: []string{"arise", "rescue", "plan", "--effort", ""}, want: []string{"auto", "quick", "normal", "deep", "exhaustive"}},
		{name: "progress choices", words: []string{"arise", "--progress", ""}, want: []string{"auto", "plain", "off"}},
		{name: "visual override", words: []string{"arise", "dispatch-conf", "--m"}, want: []string{"--merge-tool"}},
		{name: "preferences", words: []string{"arise", "config", "show", "history."}, want: []string{"history.format", "history.incomplete.format", "history.stats.format"}},
		{name: "search format", words: []string{"arise", "config", "show", "--json", "se"}, want: []string{"search.format"}},
		{name: "preferences JSON", words: []string{"arise", "config", "show", "--j"}, want: []string{"--json"}},
		{name: "history layouts", words: []string{"arise", "history", "--format", ""}, want: []string{"compact", "default"}},
		{name: "history stats layout", words: []string{"arise", "history", "stats", "--format", ""}, want: []string{"default"}},
		{name: "history options", words: []string{"arise", "history", "stats", "--"}, want: []string{"--log", "--since", "--until", "--kind", "--limit", "--utc", "--format", "--json", "--help"}},
		{name: "profile list options", words: []string{"arise", "profile", "list", "--"}, want: []string{"--all", "--json", "--help"}},
		{name: "profile plan options", words: []string{"arise", "profile", "plan", "--"}, want: []string{"--json", "--help"}},
		{name: "profile why options", words: []string{"arise", "profile", "why", "--"}, want: []string{"--json", "--help"}},
		{name: "profile diff options", words: []string{"arise", "profile", "diff", "--"}, want: []string{"--explain", "--json", "--help"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string{completion}, test.words...)
			command := exec.Command("bash", append([]string{"-c", completionHarness, "completion-test"}, args...)...)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("bash completion failed: %v\n%s", err, output)
			}
			got := strings.Fields(string(output))
			if strings.Join(got, "\n") != strings.Join(test.want, "\n") {
				t.Fatalf("completion = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompletionCommandsMatchCLIRegistry(t *testing.T) {
	help, err := os.ReadFile("../cmd/arise/help.go")
	if err != nil {
		t.Fatal(err)
	}
	completion, err := os.ReadFile("arise-completion.bash")
	if err != nil {
		t.Fatal(err)
	}
	entryPattern := regexp.MustCompile(`(?m)^\s*"([^"]+)":\s+\{`)
	var registered []string
	for _, match := range entryPattern.FindAllStringSubmatch(string(help), -1) {
		registered = append(registered, match[1])
	}
	commandPattern := regexp.MustCompile(`local commands="([^"]+)"`)
	match := commandPattern.FindStringSubmatch(string(completion))
	if len(match) != 2 {
		t.Fatal("completion command registry not found")
	}
	completed := strings.Fields(match[1])
	sort.Strings(registered)
	sort.Strings(completed)
	if strings.Join(registered, "\n") != strings.Join(completed, "\n") {
		t.Fatalf("completion commands = %v, CLI commands = %v", completed, registered)
	}
}

const completionHarness = `
_init_completion() {
    words=("${COMP_WORDS[@]}")
    cword=$COMP_CWORD
    cur=${COMP_WORDS[COMP_CWORD]}
    if (( COMP_CWORD > 0 )); then
        prev=${COMP_WORDS[COMP_CWORD-1]}
    else
        prev=
    fi
}
completion_file=$1
shift
COMP_WORDS=("$@")
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
source "$completion_file" || exit 1
_arise || exit 1
printf '%s\n' "${COMPREPLY[@]}"
`
