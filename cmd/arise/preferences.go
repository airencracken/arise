package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/airencracken/arise/internal/ariseconfig"
)

var searchOption = ariseconfig.Option{Key: "search.format", Default: "default"}

// Explicit output choices (including an empty --format=) bypass saved
// formats, so a broken file cannot prevent a machine-readable query.
func applySearchFormat() error {
	if *searchJSON || *searchBrief || *searchOnlyNames || *searchCountOnly || *searchVersions || *searchCompact || *searchDump || *searchPrint != "" || *searchFormat != "" {
		return nil
	}
	explicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "search-format" {
			explicit = true
		}
	})
	if explicit {
		return nil
	}
	rows, err := ariseconfig.Load(targetPrefix(), searchOption)
	if err != nil {
		return err
	}
	s := rows[0]
	if err := validateSearchPreference(s); err != nil {
		return err
	}
	if s.Value != searchOption.Default {
		*searchFormat = s.Value
	}
	return nil
}

func validateSearchPreference(s ariseconfig.Setting) error {
	if s.Value == "" {
		return fmt.Errorf("%s: %s requires a pattern or default", s.Origin(), s.Key)
	}
	return nil
}

type preference struct {
	option   ariseconfig.Option
	validate func(ariseconfig.Setting) error
}

func historyPreference(mode string) preference {
	return preference{historyOption(mode), func(s ariseconfig.Setting) error {
		_, err := preferenceHistoryFormat(s, mode)
		return err
	}}
}

// Only list registered presentation settings. Never dump arbitrary config
// lines or environment variables into the report.
func effectivePreferences(key string) ([]ariseconfig.Setting, error) {
	all := []preference{
		historyPreference("list"),
		historyPreference("incomplete"),
		historyPreference("stats"),
		{searchOption, validateSearchPreference},
	}
	var options []ariseconfig.Option
	var selected []preference
	for _, pref := range all {
		if key == "" || key == pref.option.Key {
			options = append(options, pref.option)
			selected = append(selected, pref)
		}
	}
	if len(options) == 0 {
		return nil, fmt.Errorf("unknown preference %q", key)
	}
	rows, err := ariseconfig.Load(targetPrefix(), options...)
	if err != nil {
		return nil, err
	}
	for i, s := range rows {
		if err := selected[i].validate(s); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func runConfigShow(args []string) int {
	flags := flag.NewFlagSet("config show", flag.ContinueOnError)
	jsonMode := flags.Bool("json", *jsonOutput, "print settings and their sources as JSON")
	flags.Usage = func() { writeCommandHelp(os.Stderr, "config") }
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() > 1 || flags.NArg() == 1 && flags.Arg(0) == "" {
		fmt.Fprintln(os.Stderr, "Usage: arise config show [--json] [key]")
		return 2
	}
	rows, err := effectivePreferences(flags.Arg(0))
	if err != nil {
		fmt.Fprintf(os.Stderr, "config show: %v\n", err)
		return 2
	}
	if *jsonMode {
		return emitResults("config", "show", rows, 0)
	}
	for _, s := range rows {
		source := s.Source
		if s.Path != "" {
			source += " " + historyText(s.Origin())
		}
		if _, err := fmt.Fprintf(os.Stdout, "%s = %s  (%s)\n", s.Key, s.Value, source); err != nil {
			fmt.Fprintf(os.Stderr, "config show: write: %v\n", err)
			return 1
		}
	}
	return 0
}
