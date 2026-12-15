package main

import (
	"fmt"
	"io"
)

type commandHelpEntry struct {
	Usage   string
	Summary string
}

var commandHelp = map[string]commandHelpEntry{
	"sync":              {"arise sync [repository...]", "Synchronize repositories and refresh the resolver index."},
	"index":             {"arise index", "Refresh the resolver metadata index."},
	"install":           {"arise install [--effort LEVEL] [options] <atom|set>...", "Resolve and install packages. --effort controls advice on conflicts only."},
	"uninstall":         {"arise uninstall [options] <name|atom>...", "Verify and remove matching installed packages. Short names must be unambiguous; atoms may restrict version, slot, or repository."},
	"unmerge":           {"arise unmerge [options] <name|atom>...", "Alias for uninstall."},
	"remove":            {"arise remove [options] <name|atom>...", "Alias for uninstall."},
	"select":            {"arise select <installed-atom>", "Add an installed package to the world set."},
	"recover":           {"arise recover <status|rollback|inspect-set|plan-rollback|restore-set|verify-set|prune-sets> ...", "Inspect or apply journal and recovery-set operations."},
	"query":             {"arise query [--versions|--ebuild [--local|--include-masked]|--best-visible [--type=...]|--all-best-visible|--metadata=KEY,... [--type=ebuild|binary|installed]|--expand-virtual] [atom...]", "Query indexed repository metadata."},
	"state":             {"arise state [json|fixture|installed|installed-cpv|available|available-cpv]", "Inspect installed and repository state."},
	"search":            {"arise search [options] <term>...", "Search indexed packages."},
	"installed":         {"arise installed [--versions|--match|--has|--best|--contents|--owner|--uses|--size|--check] [argument...]", "Inspect installed packages."},
	"info":              {"arise info [--value|--repositories|--repo-path|--repository-config|--masters|--eclasses|--eclass-path|--license-path|--preserved-libs|--is-protected|--filter-protected|--colors] [argument...]", "Show system, repository, and Arise configuration information."},
	"inspect":           {"arise inspect [--json] [--strict] [--locked] [--target-kernel=RELEASE] <atom>", "Explain installed and prospective package state from one consistent snapshot."},
	"profile":           {"arise profile <show|list|diff> [--explain] [--json] [profile...]", "Inspect, list, or compare repository profiles and inherited policy."},
	"history":           {"arise history [list|stats|incomplete] [--log FILE] [--since DATE] [--until DATE] [--kind KIND] [--limit N] [--utc] [--json] [package|glob...]", "Inspect merge, removal, and sync history with readable timings and statistics."},
	"audit":             {"arise audit <python|perl> [options]", "Audit language package state."},
	"perl-cleaner":      {"arise perl-cleaner <mode> [options]", "Repair packages affected by Perl transitions."},
	"python-cleaner":    {"arise python-cleaner <--check|--pretend|--fix|--resume> [--probe] [--remove-unavailable]", "Plan or apply validated Python recovery."},
	"maintain":          {"arise maintain <world|moveinst|merges|resume|vdb> ...", "Run installed-state maintenance operations."},
	"bug-report":        {"arise bug-report [options]", "Create a reviewable local diagnostic bundle."},
	"plan-diff":         {"arise plan-diff [--json] BEFORE AFTER", "Compare package actions in two saved plans."},
	"why":               {"arise why [--installed] ATOM", "Trace installed dependency paths, active USE conditions and available alternatives."},
	"simulate":          {"arise simulate <--remove ATOM ...|--enable-use FLAG [ATOM ...]|--disable-use FLAG [ATOM ...]|@world>", "Compare installed dependencies before and after a hypothetical change, or preview a world update."},
	"solve":             {"arise solve [--effort LEVEL] [--keep ATOM] [--no-removals] [--no-downgrades] [--minimize-rebuilds] [--prefer-binary] [ATOM ...|@world]", "Compare independently validated repairs without changing packages or configuration."},
	"rescue":            {"arise rescue [--effort LEVEL] [plan [--binary] [ATOM ...]|apply [ATOM ...]|bootstrap [--python 3.X] [--create]|launchers [--from-root DIR] [--fix]|tools [--from-root DIR] [--fix] [NAME ...]|cache [--fetch] URL ATOM ...|work [--clean]]", "Run arise rescue to diagnose installed packages and review a repair in your terminal. It can remove obsolete packages. Use --pretend to preview only. Scripted package changes require a reviewed rescue apply plan. Check missing build tools against a trusted stage3 with rescue tools --from-root DIR. Preview missing Python and Portage entry points with rescue launchers. Restoring files requires --fix and --approve-plan-sha256. Use rescue bootstrap to check for temporary entry points without a backup. Add --create to create them in a private directory. Source repair effort can be quick, normal, deep or exhaustive. Omit --effort to escalate from normal to deep if needed."},
	"doctor":            {"arise doctor <rescue|portage|linkage|storage|vdb|deps|llvm|package-use|package-policy|world|all>", "Inspect storage, VDB integrity or Portage configuration without modifying it."},
	"dispatch-conf":     {"arise dispatch-conf [PATH ... | --history FILE | --restore FILE [0-9]]", "Review protected updates. Add or pick new settings, use a visual editor or restore a saved version."},
	"quickpkg":          {"arise quickpkg [--gpkg] <atom>", "Create a binary package from an installed package."},
	"depclean":          {"arise depclean --pretend [atom ...]", "Preview orphan removal. With targets, keep all packages outside the requested set."},
	"prune":             {"arise prune", "Plan removal of superseded installed package versions."},
	"env-update":        {"arise env-update", "Regenerate the system environment."},
	"ldconfig":          {"arise ldconfig", "Refresh the dynamic linker cache."},
	"config":            {"arise config <installed-atom>", "Run an installed package's pkg_config phase."},
	"news":              {"arise news <list|read NUMBER|read all|display NUMBER>", "List numbered news, mark items read, or display an item."},
	"deselect":          {"arise deselect <atom>", "Remove a package from the world set."},
	"preserved-rebuild": {"arise preserved-rebuild", "Rebuild consumers of preserved libraries."},
	"revdep-rebuild":    {"arise revdep-rebuild", "Find and rebuild broken reverse dependencies."},
	"bench":             {"arise bench", "Run resolver performance benchmarks."},
}

var commandOrder = []string{
	"sync", "index", "install", "uninstall", "unmerge", "remove", "select", "recover",
	"query", "state", "search", "installed", "info", "inspect", "profile", "history", "audit", "perl-cleaner",
	"python-cleaner", "maintain", "bug-report", "plan-diff", "why", "simulate", "solve", "rescue", "doctor", "dispatch-conf", "quickpkg",
	"depclean", "prune", "env-update", "ldconfig", "config", "news", "deselect",
	"preserved-rebuild", "revdep-rebuild", "bench",
}

func knownCommand(command string) bool {
	_, ok := commandHelp[command]
	return ok
}

func isHelpRequest(args []string) bool {
	return len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help")
}

func writeCommandHelp(writer io.Writer, command string) bool {
	entry, ok := commandHelp[command]
	if !ok {
		return false
	}
	fmt.Fprintf(writer, "Usage: %s\n\n%s\n", entry.Usage, entry.Summary)
	return true
}
