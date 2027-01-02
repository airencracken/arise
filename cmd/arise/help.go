package main

import (
	"fmt"
	"io"
	"strings"
)

type commandHelpEntry struct {
	Usage   string
	Summary string
}

var commandHelp = map[string]commandHelpEntry{
	"commands":          {"arise commands [--tui|--package CATEGORY/PACKAGE] [filter]", "Find recorded command names, symlinks, and owning packages in standard command directories. Search by package or path. Use --verbose or --json for details."},
	"libraries":         {"arise libraries [--tui|--package CATEGORY/PACKAGE] [filter]", "Find shared library providers and direct consumers by SONAME and ABI in installed ELF records. Use --verbose or --json for paths. Run doctor linkage to verify live files."},
	"tui":               {"arise tui", "Open the optional system dashboard. Press s to sort, S to reverse, j/k to move, J/K to page, / to search, and ? for more keys. In Packages, stage installs with + and removals with -. Press Enter for versions or P for pending changes. In Pending use f to compare verified USE fixes, e to edit USE, d to compare builds, w to save a draft, o to reopen one, / to search, and n/N to jump to warnings and removals. Use --pretend tui for review only."},
	"use":               {"arise use [--tui|--flag NAME] [filter]", "Browse installed flags, their descriptions and policy sources, and preview changes."},
	"sets":              {"arise sets [--tui] [@NAME]", "List expanded targets, including @changed-subslot, @changed-deps, @downgrade, @unavailable, @golang-rebuild, and @rust-rebuild. Preview with arise explore @NAME --plain."},
	"slots":             {"arise slots [--tui] [category/package | --retire =category/package-version]", "Compare slots and subslot bindings. Use --retire to see what depends on one exact version and what removal could break. This check is read-only."},
	"overlays":          {"arise overlays [--tui|--fetch] [filter] | --without NAME [--set @NAME]", "Browse configured repositories, installed packages, and the cached Gentoo overlay catalog. Use --fetch for a fresh list. Preview updates without one repository with --without, defaulting to @world. In the dashboard press i for local repositories or f to fetch."},
	"alternatives":      {"arise alternatives [--tui] [filter]", "Inspect selected system links and available toolchains without running eselect modules."},
	"sync":              {"arise sync [repository...]", "Synchronize repositories and refresh the resolver index. Set sync-type in repos.conf to git, rsync, zipfile, tarball, or webrsync. Set sync-openpgp-key-path to verify signed archives. Webrsync requires signed daily snapshots. Use an empty location for a new archive overlay."},
	"index":             {"arise index", "Refresh the index and reevaluate missing or stale metadata."},
	"install":           {"arise install [--effort LEVEL] [options] <atom|set>...", "Resolve and install packages. --effort controls advice on conflicts only."},
	"uninstall":         {"arise uninstall [options] <name|atom>...", "Verify and remove matching installed packages. Use --pretend to review the order. Consumers may move ahead of their providers. Short names must be unambiguous. Atoms may restrict version, slot, or repository."},
	"unmerge":           {"arise unmerge [options] <name|atom>...", "Alias for uninstall."},
	"remove":            {"arise remove [--with-deps] <atom>...", "Ordinary removal is an alias for uninstall. With --with-deps, specify exact world entries. Preview with --pretend, then repeat with --approve-plan FILE to remove those packages and their unused dependencies."},
	"select":            {"arise select <installed-atom>", "Add an installed package to the world set."},
	"recover":           {"arise recover <status|rollback|inspect-set|plan-rollback|restore-set|undo-cleanup|verify-set|pin-set|unpin-set|prune-sets> ...", "Start with arise recover status to see all active operations and the last three finished journals. If an active operation has stopped, preview it with arise --pretend recover rollback ID. Use arise --verbose recover status for every journal and recorded path. Preview recover undo-cleanup PATH to restore removed packages and their original world selections. Preview recover prune-sets configured or specify a count. Protect a set with recover pin-set ID and release it with recover unpin-set ID."},
	"query":             {"arise query [--versions|--ebuild [--local|--include-masked]|--best-visible [--type=...]|--all-best-visible|--metadata=KEY,... [--type=ebuild|binary|installed]|--expand-virtual] [atom...]", "Query indexed repository metadata."},
	"state":             {"arise state [json|fixture|installed|installed-cpv|available|available-cpv]", "Inspect installed and repository state."},
	"search":            {"arise search [--system|--world] [options] [term]", "Search the index and installed packages. In search --tui, press i for installed packages and Enter to choose a version. Press p to preview the selected recipe. Use --system for profile roots or --world to include your selections. Save a pattern in search.format or use --format= to ignore it for one search."},
	"installed":         {"arise installed [--versions|--match|--has|--best|--contents|--owner|--uses|--size|--check] [argument...]", "Inspect installed packages. If a record is missing from the list, run arise doctor vdb. Use --verbose installed --uses ATOM to show recorded flags and their descriptions."},
	"info":              {"arise info [--value|--repositories|--repo-path|--repository-config|--masters|--eclasses|--eclass-path|--license-path|--use-desc|--preserved-libs|--is-protected|--filter-protected|--colors] [argument...]", "Show system settings and installed versions named by profiles/info_pkgs. Look up USE descriptions with --use-desc REPO FLAG or REPO CATEGORY/PACKAGE:FLAG. Use --license-path REPO LICENSE to check a license file in the repository or its masters. Use arise --json info for the complete package list. Pass absolute paths under EROOT to --is-protected or pipe one path per line to --filter-protected. For Gentoo Prefix, set EPREFIX and check EROOT and VDB_PATH with --value. Prefix supports inspection, source previews, --buildpkgonly and local config. Use --usepkgonly for matching local binaries on a mounted ROOT. Live Prefix merges are disabled."},
	"inspect":           {"arise inspect [--json] [--strict] [--locked] [--target-kernel=RELEASE] <atom>", "Compare versions, USE, dependencies and kernel requirements. Inspect omits unsupported or stale metadata and reports diagnostics. Use --strict to reject partial evidence or --json for arise.package-inspect.v2."},
	"profile":           {"arise profile <show|list|diff|why|plan> [options] [args...]", "Compare inherited settings with diff. Trace defaults and overrides with profile why VARIABLE [REPO:PROFILE]. Use profile plan REPO:PROFILE or press p in the profile dashboard to compare @world builds, removals, and cost without switching profiles."},
	"history":           {"arise history [list|current|insights|stats|incomplete|transactions|changes] [options] [package|glob...]", "Use history insights [--tui] [--binhost configured] firefox to compare slow merges, settings groups, and binary candidates. Watch builds with history --tui in the optional terminal build. Press b for time by package, Enter for a chart, or t to switch palettes. Use history current or history -c for live merge times and estimates. Add --details for distributions or --within 15m for historical completion counts. Review package timings, Arise transactions, and changes since the last recorded world update."},
	"audit":             {"arise audit <cleanup|dependencies|plan|world|binary|python|perl> [options]", "Rank cleanup candidates and protected retired slots. Compare installed dependency declarations with matching cached recipes. Run audit plan --tui @system to compare binary savings for an update, review costly world selections, and compare local or hosted builds. Check Python or Perl package state."},
	"perl-cleaner":      {"arise perl-cleaner <mode> [options]", "Repair packages affected by Perl transitions."},
	"python-cleaner":    {"arise python-cleaner <--check|--pretend|--fix|--resume> [--probe] [--remove-unavailable]", "Plan or apply validated Python recovery."},
	"maintain":          {"arise maintain <world|moveinst|merges|resume|vdb> ...", "Run installed-state maintenance operations."},
	"bugs":              {"arise bugs [--tui] [--all] [--limit N] <category/package[-version]|ID|--search TEXT|--comments TEXT>", "Search public Gentoo Bugzilla by package, bug number, literal title text, or comment text. Searches return the 20 most recently updated open matches by default. Use --all for closed reports too or --limit 1 to 100. A bug number includes closed reports automatically. A version prioritizes exact title matches locally. Comment searches may take a minute. Only the package name, bug number, or explicit text is sent. No logs are uploaded."},
	"bug-report":        {"arise bug-report [options]", "Create a reviewable local diagnostic bundle."},
	"plan-diff":         {"arise plan-diff [--json] BEFORE AFTER", "Compare package actions in two saved plans."},
	"why":               {"arise why [--installed|--keep|--trace|--suggest|--tui] ATOM", "Use --trace for all selection roots, direct dependencies, USE conditions, cycles, and ELF consumers. Try --suggest for a read-only consumer rebuild preview. With --keep, check each installed version separately and look for rebuild or upgrade candidates."},
	"simulate":          {"arise simulate <--remove ATOM ...|--enable-use FLAG [ATOM ...]|--disable-use FLAG [ATOM ...]|@SET>", "Preview a change and check affected packages."},
	"solve":             {"arise solve [--tui] [--avoid CATEGORY/PACKAGE[:SLOT]] [--keep-use CATEGORY/PACKAGE[:SLOT]:FLAG] [--minimize-build-time] [--effort LEVEL] [--keep ATOM] [--no-removals] [--no-downgrades] [--minimize-rebuilds] [--prefer-binary] [ATOM ...|@world]", "Compare verified plans. Try solve @world --avoid dev-lang/rust to avoid building Rust. With explicit targets, --minimize-build-time ranks conditional USE trials with complete timing data first. Use --jobs N before solve."},
	"draft":             {"arise draft list | compare LEFT RIGHT | --tui LEFT RIGHT | show NAME | save NAME TARGET... | preview NAME [--fixes | --without CATEGORY/PACKAGE]", "Save requests and preview them against the current system. Use --remove =CATEGORY/PACKAGE-VERSION for an exact removal or put --use 'CATEGORY/PACKAGE:SLOT FLAGS' after an install target. Compare builds with --without or check USE alternatives for all install requests with --fixes. Drafts never approve or apply changes."},
	"explore":           {"arise explore CATEGORY/PACKAGE|=CATEGORY/PACKAGE-VERSION|@SET [--use FLAG] [--cost FLAG|--fixes|--keywords|--keyword =CPV::REPO|--graph dot|mermaid] [--plain|--json]", "Compare temporary USE changes with --plain, global --json, or --graph. Add ::repository to select a specific origin. Explore USE changes in a read-only terminal session. Use --json for a single preview. Press b or repeat --cost FLAG for independent build, download, and serial time changes against the current draft. Press f or run --fixes to compare verified USE fixes or review exact testing keyword exceptions for a blocked plan. Press v or run --keywords to compare versions. Try one listed testing recipe with --keyword."},
	"rescue":            {"arise rescue [--effort LEVEL] [plan [--binary] [ATOM ...]|apply [ATOM ...]|cycles|bootstrap-plan @world|history [--fetch] [--commits N] [--timeout DURATION] =CPV|verify TARGET|bootstrap [--python 3.X] [--create]|launchers [--from-root DIR] [--fix]|tools [--from-root DIR] [--fix] [NAME ...]|cache [--fetch] URL ATOM ...|work [--clean]]", "For a mounted Gentoo Prefix, use rescue plan [--from-root DIR] [--tui] to review missing launchers and tools. Use --approve-plan-sha256 DIGEST rescue apply with the same backup to restore them. For native systems, diagnose installed packages and review a repair. Repairs can remove obsolete packages. Use rescue history to check an intermediate upgrade in local Git history without changing the checkout. Add --fetch to extend shallow history temporarily. Use rescue cycles to rehearse temporary removals and exact reinstalls for a blocked @world update. This check is read-only. Use --pretend to preview only. See rescue verify --help to test installed programs separately on a trusted system. Scripted package changes require a reviewed rescue apply plan. Check missing build tools against a trusted stage3 with rescue tools --from-root DIR. Preview missing Python and Portage entry points with rescue launchers. Restoring files requires --fix and --approve-plan-sha256. Use rescue bootstrap to check for temporary entry points without a backup. Add --create to create them in a private directory. Save rescue.effort as auto, quick, normal, deep, or exhaustive. Use --effort auto to escalate from normal to deep if needed. For rescue plan or apply with explicit source atoms, --recovery-policy=strict (default) requires clean dependencies. Use --recovery-policy=targeted to defer unchanged, unrelated dependency findings. Review them with arise doctor deps."},
	"doctor":            {"arise doctor <health|network|graphics|session|rescue|portage|linkage|storage|vdb|deps|llvm|package-use|package-policy|world|all>", "Start with arise doctor health for pending work, installed packages, build space, and protected updates. Use arise doctor rescue for installed packages or arise doctor all for configuration. Use --verbose for every finding or --json for scripts. Use network, graphics, or session to inspect ROOT without an index. Run arise doctor storage for index, cache, journal, and recovery usage. Run arise doctor deps --suggest to look up rebuild targets."},
	"dispatch-conf":     {"arise dispatch-conf [[--editor CMD] [--merge-tool CMD] [PATH ...] | --history FILE | --restore FILE [0-9]]", "Review protected updates. Use --editor for e and --merge-tool for v. Save defaults in arise.conf with dispatch-conf.editor and dispatch-conf.merge-tool. Use default to inherit the existing environment and dispatch-conf configuration."},
	"quickpkg":          {"arise quickpkg [--gpkg] <atom>", "Create a binary package from an installed package."},
	"clean":             {"arise clean <distfiles|binpkgs|builds|failed-builds|journals|cache|git|all> [--older-than 7d] [--keep N] [--keep-versions N] [--deep] [--json] [--apply]", "Use clean git to trim one synchronized package checkout to HEAD. Git, journals, and failed-builds are excluded from all. Use clean journals for old committed backup files and clean failed-builds for tracked failure directories. Both enforce a minimum age of 24 hours. Preview unused downloads, binary packages, abandoned builds, and private index copies. With binpkgs or all, --keep-versions N keeps all builds of the newest N versions per package, slot, repository, and host tuple. Only --apply removes files. --pretend always wins. --deep also considers uninstalled packages still available. --keep protects the newest N packages per slot and N index copies per cache. For journals it protects the newest N commits."},
	"depclean":          {"arise depclean [--pretend] [--graph dot|mermaid] [atom ... | --keep =CPV ... | --since-last-update | --after-deselect world-entry ...]", "Preview cleanup from installed records even if @world cannot update. With atoms, keep everything else. With --after-deselect, simulate dropping exact world entries and include their unused dependencies. Use --since-last-update for newly orphaned versions from the last recorded Arise world update. Without arguments, review all orphans. Repeat --keep =CATEGORY/PACKAGE-VERSION to retain exact versions and their dependencies in that scope. In depclean --tui, Space toggles a pin and u clears all pins. With --pretend, --graph dot or --graph mermaid writes a graph to stdout. Arrows point from consumers to providers. Use a separate preview for JSON or saved plans. Use --pretend --save-plan FILE before the command. Execution requires a matching --approve-plan FILE or --approve-plan-sha256 DIGEST and creates recovery backups first."},
	"prune":             {"arise prune", "Plan removal of superseded installed package versions."},
	"env-update":        {"arise env-update", "Regenerate the system environment."},
	"ldconfig":          {"arise ldconfig", "Refresh the dynamic linker cache."},
	"config":            {"arise config show [--json] [KEY] | arise config <installed-atom>", "Use show to inspect preferences and their sources without running package code. Set preferences in ~/.config/arise/arise.conf or /etc/arise/arise.conf. With an installed atom, check RDEPEND and PDEPEND, then run a trusted package's pkg_config phase. It may prompt for input. Use --pretend to identify the target without running code. A Prefix requires ROOT=/, its own VDB and configuration, and a matching installed EPREFIX."},
	"news":              {"arise news <list|read NUMBER|read all|display NUMBER|plan [--since DATE|--item ID] [--export FILE] [--json]>", "List numbered news, mark items read, or display an item. In news --tui press i to switch between current and all articles. Use news plan for applicable unread news and independent package previews. Export a review-only script with --export FILE."},
	"deselect":          {"arise deselect <atom>", "Remove a package from the world set."},
	"preserved-rebuild": {"arise preserved-rebuild --pretend", "Inspect preserved library consumers and review unavailable slots. Use arise --pretend @preserved-rebuild to plan rebuilds."},
	"revdep-rebuild":    {"arise revdep-rebuild --pretend", "List installed packages with unresolved ELF dependencies."},
	"bench":             {"arise bench", "Run resolver performance benchmarks."},
}

var commandOrder = []string{
	"tui", "commands", "libraries", "use", "alternatives", "sets", "slots", "overlays",
	"sync", "index", "install", "uninstall", "unmerge", "remove", "select", "recover",
	"query", "state", "search", "installed", "info", "inspect", "profile", "history", "audit", "perl-cleaner",
	"python-cleaner", "maintain", "bugs", "bug-report", "plan-diff", "why", "simulate", "solve", "explore", "draft", "rescue", "doctor", "dispatch-conf", "quickpkg",
	"clean", "depclean", "prune", "env-update", "ldconfig", "config", "news", "deselect",
	"preserved-rebuild", "revdep-rebuild", "bench",
}

func knownCommand(command string) bool {
	_, ok := commandHelp[command]
	return ok
}

func isHelpRequest(args []string) bool {
	return len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help")
}

func writeTransactionHelp(writer io.Writer) {
	fmt.Fprintln(writer, "\nUse history changes [--json] to compare installed packages, policy, indexed recipes, and applicable news with the last recorded world update.")
	fmt.Fprintln(writer, "\nUse transactions for Arise runs in /var/log/arise/transactions.log.")
	fmt.Fprintln(writer, "An open run has no recorded finish. Check for active jobs before recovery.")
	fmt.Fprintln(writer, "Use --verbose for IDs and every package. --kind and --format apply only to Portage logs.")
}

func writeCommandHelp(writer io.Writer, command string) bool {
	entry, ok := commandHelp[command]
	if !ok {
		return false
	}
	fmt.Fprintf(writer, "Usage: %s\n\n", helpSynopsis(entry.Usage))
	if terminalRoute(command, []string{"--tui"}) || command == "history" || command == "explore" {
		fmt.Fprintln(writer, dashboardStatus)
		fmt.Fprintln(writer)
	}
	for _, sentence := range strings.SplitAfter(entry.Summary, ". ") {
		fmt.Fprintln(writer, strings.TrimSpace(sentence))
	}
	switch command {
	case "rescue", "python-cleaner", "perl-cleaner", "news", "search", "doctor", "recover", "depclean", "clean", "profile", "dispatch-conf":
		fmt.Fprintf(writer, "\nOptional terminal view   arise %s --tui\n", command)
	}
	if command == "history" {
		writeTransactionHelp(writer)
		fmt.Fprintln(writer, "\nFilters  [--log FILE] [--since DATE] [--until DATE] [--kind KIND] [--limit N]")
		fmt.Fprintln(writer, "Output   [--utc] [--json | --format PATTERN]")
		writeHistoryFormatHelp(writer)
	}
	fmt.Fprintln(writer, "\nExamples")
	for _, example := range commandExamples[command] {
		fmt.Fprintf(writer, "  %s\n", example)
	}
	if command == "install" {
		fmt.Fprintln(writer, "\nPut global flags before install. Use --ask to confirm changes.")
		fmt.Fprintln(writer, "  --jobs=N           Build up to N ready packages at a time. Parallel builds can use temporary GPKGs.")
		fmt.Fprintln(writer, "  --compiler-jobs=N  Share N slots across cooperating Make and Ninja builds.")
		fmt.Fprintln(writer, "  --check-bugs       Search Gentoo Bugzilla by package name after a source build fails.")
		fmt.Fprintln(writer, "  --smart-jobs       Use past timings, memory, and CPU to choose ready builds.")
		fmt.Fprintln(writer, "  --show-estimates   Show timing coverage and estimated completion.")
		fmt.Fprintln(writer, "  --progress=MODE    Use auto, plain lines, or off.")
		fmt.Fprintln(writer, "  --strictness=MODE  Use portage ordering rules (default) or full pms rules.")
		fmt.Fprintln(writer, "Save install.smart-jobs and install.show-estimates in arise.conf.")
		fmt.Fprintln(writer, "Use --smart-jobs=false or --show-estimates=false to override them.")
	}
	return true
}

// Break long option lists only at alternatives, keeping each flag with
// its operand. This also keeps short command synopses on one line.
func helpSynopsis(usage string) string {
	var out strings.Builder
	width := len("Usage: ")
	for i, item := range strings.Split(usage, "|") {
		if i != 0 {
			if width+1+len(item) > 78 {
				out.WriteString("\n       |")
				width = 8
			} else {
				out.WriteByte('|')
				width++
			}
		}
		out.WriteString(item)
		width += len(item)
	}
	return out.String()
}
