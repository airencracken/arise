package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/airencracken/arise/internal/clean"
	"github.com/airencracken/arise/internal/ingest"
)

var cleanAge = newPreference("clean.older-than", "7d", func(value string) error { _, err := retentionAge(value); return err })
var cleanKeep = newPreference("clean.keep", "1", func(value string) error {
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return fmt.Errorf("expected a nonnegative integer")
	}
	return nil
})

func retentionAge(value string) (time.Duration, error) {
	unit := time.Hour
	if len(value) > 1 {
		switch value[len(value)-1] {
		case 'w':
			unit *= 7 * 24
		case 'd':
			unit *= 24
		case 'h':
		default:
			return 0, fmt.Errorf("expected an age such as 24h, 7d or 2w")
		}
		n, err := strconv.ParseUint(value[:len(value)-1], 10, 64)
		if err == nil && n <= uint64((1<<63-1)/unit) {
			return time.Duration(n) * unit, nil
		}
	}
	return 0, fmt.Errorf("invalid retention age %q", value)
}

func cleanOptions(args []string) (clean.Options, bool, error) {
	var o clean.Options
	if len(args) == 0 {
		return o, false, fmt.Errorf("choose distfiles, binpkgs, builds, failed-builds, journals, cache, git, or all")
	}
	o.Target = args[0]
	switch o.Target {
	case "cache", "distfiles", "binpkgs", "all", "builds", "git", "journals", "failed-builds":
	default:
		return o, false, fmt.Errorf("unknown cleanup target %q", o.Target)
	}
	flags := flag.NewFlagSet("clean", flag.ContinueOnError)
	flags.Usage = func() { writeCommandHelp(os.Stderr, "clean") }
	machine := flags.Bool("json", *jsonOutput, "emit JSON")
	apply := flags.Bool("apply", false, "remove the listed files")
	flags.BoolVar(&o.Deep, "deep", *deep, "also consider packages still available")
	age := flags.String("older-than", "", "minimum age")
	keep := flags.String("keep", "", "minimum number to keep")
	flags.IntVar(&o.KeepVersions, "keep-versions", 0, "keep all builds of the newest N distinct binary versions")
	if err := flags.Parse(args[1:]); err != nil {
		return o, false, err
	}
	if flags.NArg() != 0 {
		return o, false, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	explicit := explicitFlags(flags)
	if explicit["keep-versions"] && (o.Target != "binpkgs" && o.Target != "all" || o.KeepVersions < 0) {
		return o, false, fmt.Errorf("--keep-versions requires a nonnegative count for binpkgs or all")
	}
	if (o.Target == "journals" || o.Target == "failed-builds") && (o.Deep || explicit["deep"]) {
		return o, false, fmt.Errorf("--deep does not apply to %s", o.Target)
	}
	if o.Target == "git" {
		if explicit["older-than"] || explicit["keep"] || explicit["deep"] || o.Deep {
			return o, false, fmt.Errorf("clean git keeps only HEAD. Age, keep, and deep options do not apply")
		}
		o.Repositories = []string{*repoPath}
		o.VDB, o.Resume, o.Journal = *vdbDir, *resumeFile, *journalDir
		o.Root = commandEnv("ROOT", "/")
		o.Apply = *apply && !*pretend
		return o, *machine, nil
	}
	var defaults []preference
	if !explicit["older-than"] {
		defaults = append(defaults, cleanAge)
	}
	usesKeep := o.Target == "all" || o.Target == "binpkgs" || o.Target == "cache" || o.Target == "journals"
	if !explicit["keep"] && usesKeep {
		defaults = append(defaults, cleanKeep)
	}
	prefs, err := loadPreferences(defaults...)
	if err != nil {
		return o, false, err
	}
	for _, v := range prefs {
		if v.Key == cleanAge.option.Key {
			*age = v.Value
		} else {
			*keep = v.Value
		}
	}
	if !usesKeep && explicit["keep"] {
		return o, false, fmt.Errorf("--keep applies to binpkgs, journals, cache, or all")
	}
	if usesKeep {
		if err := cleanKeep.validate(*keep); err != nil {
			return o, false, fmt.Errorf("--keep: %w", err)
		}
		o.Keep, _ = strconv.Atoi(*keep)
	}
	o.Age, err = retentionAge(*age)
	if err != nil {
		return o, false, err
	}
	o.Apply = *apply && !*pretend
	o.Workdir, o.Distdir, o.Pkgdir = *workDir, *distfilesDir, *binpkgDir
	o.VDB, o.Resume, o.Journal = *vdbDir, *resumeFile, *journalDir
	o.Root = commandEnv("ROOT", "/")
	o.Caches = ingest.ViewRoots()
	if o.Target == "distfiles" || o.Target == "binpkgs" || o.Target == "all" {
		if o.Root != "/" && o.Apply {
			return o, false, fmt.Errorf("shared download cleanup is preview-only for mounted roots")
		}
		repos, err := maintainMoveInstRepositories(*repoPath, *portageConfigRoot)
		if err != nil {
			return o, false, err
		}
		for _, repo := range repos {
			o.Repositories = append(o.Repositories, repo.Root)
		}
	}
	return o, *machine, nil
}

func runClean(args []string) int {
	o, machine, err := cleanOptions(args)
	if err == flag.ErrHelp {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "clean:", err)
		return 2
	}
	r, err := clean.Run(commandContext, o, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "clean:", err)
		return 1
	}
	status := 0
	for _, s := range r.Sections {
		if s.Error != "" {
			status = 1
		}
	}
	if machine {
		mode := "preview"
		if !r.Preview {
			mode = "apply"
		}
		return emitResults("clean", mode, []clean.Report{r}, status)
	}
	verb := "Removed"
	if r.Preview {
		verb = "Would remove"
	}
	for _, s := range r.Sections {
		if g := s.Git; g != nil {
			printGitCleanup(g, r.Preview)
			continue
		}
		if s.Error != "" {
			fmt.Fprintf(os.Stderr, "%-10s unavailable (%s)\n", s.Kind, s.Error)
			continue
		}
		fmt.Printf("%-10s %5d items  %10s\n", s.Kind, len(s.Items), formatSize(s.Bytes))
		if !*quiet {
			for _, item := range s.Items {
				fmt.Printf("  %10s  %q  (%s)\n", formatSize(item.Bytes), item.Path, item.Reason)
			}
		}
	}
	if status != 0 {
		fmt.Printf("Partial preview. %s %s from the categories checked.\n", verb, formatSize(r.Bytes))
		return status
	}
	fmt.Printf("%s %s in total.\n", verb, formatSize(r.Bytes))
	if r.Preview && r.Bytes > 0 && !*quiet && o.Target != "git" {
		fmt.Println("Review the list, then repeat with --apply and without --pretend.")
	}
	return 0
}

func printGitCleanup(g *clean.GitSummary, preview bool) {
	qualifier := ""
	if preview {
		qualifier = " (estimate)"
	}
	fmt.Printf("Git history  |  %s  |  %s at %s\n", reportText(g.Path), reportText(g.Branch), g.Head)
	fmt.Printf("Object storage  %s before, %s after%s\n", formatSize(g.Before), formatSize(g.After), qualifier)
	if g.Changed && preview {
		fmt.Println("Keep only HEAD. This discards older Git objects, reflogs, and recovery refs. Files and branch stay in place.")
		fmt.Println("Stop Git and package jobs first. Repeat clean git with --apply to trim this checkout.")
	} else if g.Changed {
		fmt.Println("Trimmed to HEAD. Use rescue history --fetch to search older commits.")
	} else {
		fmt.Println("Already trimmed to HEAD.")
	}

}
