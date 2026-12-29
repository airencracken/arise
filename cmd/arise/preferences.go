package main

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/airencracken/arise/internal/ariseconfig"
	"github.com/airencracken/arise/internal/dispatchconf"
	"github.com/airencracken/arise/internal/resolve"
)

type preference struct {
	option   ariseconfig.Option
	validate func(string) error
	env      string // overrides both files when set
}

func newPreference(key, fallback string, validate func(string) error) preference {
	return preference{option: ariseconfig.Option{Key: key, Default: fallback}, validate: validate}
}

func historyPreference(mode string) preference {
	return preference{option: historyOption(mode), validate: func(value string) error {
		_, err := parseHistoryFormat(value, mode)
		return err
	}}
}

var (
	searchPref = newPreference("search.format", "default", func(value string) error {
		if value == "" {
			return fmt.Errorf("expected a pattern or default")
		}
		return nil
	})
	estimatesPref = newPreference("install.show-estimates", "false", validateBool)
	smartJobsPref = newPreference("install.smart-jobs", "false", validateBool)
	editorPref    = newPreference("dispatch-conf.editor", "default", dispatchconf.ValidateEditor)
	mergeToolPref = newPreference("dispatch-conf.merge-tool", "default", dispatchconf.ValidateEditor)
	colorPref     = newPreference("output.color", "auto", func(value string) error {
		if value == "" {
			return fmt.Errorf("expected auto, y, or n")
		}
		_, err := colorEnabled(value)
		return err
	})
	strictnessPref = preference{
		option:   ariseconfig.Option{Key: "resolver.strictness", Default: string(resolve.StrictnessPortage)},
		validate: validateStrictness, env: "ARISE_STRICTNESS",
	}
	progressPref = newPreference("output.progress", "auto", validateProgress)
	effortPref   = newPreference("rescue.effort", "auto", func(value string) error {
		_, err := rescueEffort(value)
		return err
	})
)

func parsePreferenceBool(value string) (bool, error) {
	switch strings.ToLower(value) {
	case "yes", "y":
		return true, nil
	case "no", "n":
		return false, nil
	default:
		return strconv.ParseBool(value)
	}
}

func validateBool(value string) error {
	if _, err := parsePreferenceBool(value); err != nil {
		return fmt.Errorf("expected true or false")
	}
	return nil
}

func validateStrictness(value string) error {
	_, err := resolve.ParseStrictness(value)
	return err
}

// Plans and checkpoints without a policy were verified with the PMS rules.
func strictnessName(recorded string) string {
	if recorded == "" {
		return string(resolve.StrictnessPMS)
	}
	return recorded
}

// strictnessHint names the setting when only a PMS ordering rule stands
// between the user and the plan Portage would accept.
func strictnessHint(cfg resolve.ResolveConfig, conflicts []string) string {
	if cfg.Strictness == resolve.StrictnessPortage || len(conflicts) == 0 {
		return ""
	}
	for _, conflict := range conflicts {
		if !strings.HasPrefix(conflict, "phase order:") || !strings.Contains(conflict, " needs RDEPEND ") || strings.Contains(conflict, "!!") || !strings.HasSuffix(conflict, " before pkg_preinst") && !strings.HasSuffix(conflict, " can retire its provider") {
			return ""
		}
	}
	return "PMS strictness rejected this order. Portage's rules may accept it. Preview with --pretend --strictness=portage."
}

func validateProgress(value string) error {
	switch value {
	case "auto", "plain", "off":
		return nil
	}
	return fmt.Errorf("expected auto, plain, or off")
}

// Only list registered settings. Never dump arbitrary config lines or
// environment variables into the report.
func effectivePreferences(key string) ([]ariseconfig.Setting, error) {
	all := []preference{
		historyPreference("list"), historyPreference("incomplete"), historyPreference("stats"),
		searchPref, estimatesPref, smartJobsPref, editorPref, mergeToolPref,
		colorPref, progressPref, strictnessPref, effortPref, cleanAge, cleanKeep, recoveryKeep,
	}
	if key == "" {
		return loadPreferences(all...)
	}
	for _, pref := range all {
		if key == pref.option.Key {
			return loadPreferences(pref)
		}
	}
	return nil, fmt.Errorf("unknown preference %q", key)
}

func loadPreferences(selected ...preference) ([]ariseconfig.Setting, error) {
	if len(selected) == 0 {
		return nil, nil
	}
	options := make([]ariseconfig.Option, len(selected))
	for i, pref := range selected {
		options[i] = pref.option
	}
	rows, err := ariseconfig.Load(targetPrefix(), options...)
	if err != nil {
		return nil, err
	}
	for i, pref := range selected {
		if value := os.Getenv(pref.env); pref.env != "" && value != "" {
			rows[i] = ariseconfig.Setting{Key: pref.option.Key, Value: value, Source: "environment " + pref.env}
		}
	}
	for i, s := range rows {
		if err := selected[i].validate(s.Value); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", s.Origin(), s.Key, err)
		}
	}
	return rows, nil
}

func useSavedColor(explicit map[string]bool) bool {
	return !explicit["color"] && os.Getenv("NO_COLOR") == "" && os.Getenv("NOCOLOR") == ""
}

func applySavedColor(s ariseconfig.Setting) error {
	if s.Source == "builtin" {
		return nil
	}
	if err := colorPref.validate(s.Value); err != nil {
		return fmt.Errorf("%s: %s: %w", s.Origin(), s.Key, err)
	}
	return configureColorOutput(s.Value)
}

// Only read settings used by this command. Assign defaults directly so a
// saved value never counts as an explicit flag during resume validation.
func applyCommandPreferences(cmd string, args []string, explicit map[string]bool) error {
	var selected []preference
	machine := *jsonOutput || slices.Contains(args, "--json") || slices.Contains(args, "--json=true")
	if cmd == "search" {
		machine = machine || *searchJSON || *searchBrief || *searchOnlyNames ||
			*searchCountOnly || *searchDump || *searchPrint != "" || *searchFormat != ""
	}
	// History reads color and layout together after parsing its local flags.
	// Diagnostics such as doctor and config show must still work with a
	// broken preferences file.
	switch cmd {
	case "install", "update", "sync", "index", "info", "inspect", "news",
		"profile", "python-cleaner", "search", "dispatch-conf", "deselect":
		if !machine && useSavedColor(explicit) {
			selected = append(selected, colorPref)
		}
	}
	switch cmd {
	case "install", "update", "sync", "index", "solve", "rescue":
		if !machine && !*quiet && !explicit["progress"] && !(cmd == "rescue" && unsupportedEffort(args)) {
			selected = append(selected, progressPref)
		}
	}
	if usesResolver(cmd) {
		if !explicit["strictness"] {
			selected = append(selected, strictnessPref)
		} else if err := validateStrictness(*strictnessMode); err != nil {
			return fmt.Errorf("--strictness: %w", err)
		}
	}
	switch cmd {
	case "install", "update":
		if !explicit["show-estimates"] && !machine && !*quiet && !*fetchOnly {
			selected = append(selected, estimatesPref)
		}
		if !explicit["smart-jobs"] && !*resume {
			selected = append(selected, smartJobsPref)
		}
	case "search":
		if !machine && !explicit["search-format"] && !*searchVersions && !*searchCompact {
			selected = append(selected, searchPref)
		}
	}
	rows, err := loadPreferences(selected...)
	if err != nil {
		return err
	}
	for _, s := range rows {
		switch s.Key {
		case colorPref.option.Key:
			if err := configureColorOutput(s.Value); err != nil {
				return err
			}
		case progressPref.option.Key:
			*progressMode = s.Value
		case strictnessPref.option.Key:
			*strictnessMode = s.Value
		case estimatesPref.option.Key:
			*showEstimates, _ = parsePreferenceBool(s.Value)
		case smartJobsPref.option.Key:
			*smartJobs, _ = parsePreferenceBool(s.Value)
		case searchPref.option.Key:
			if s.Value != searchPref.option.Default {
				*searchFormat = s.Value
			}
		}
	}
	return nil
}

// Commands that never plan a transaction must not fail on this setting.
func usesResolver(cmd string) bool {
	switch cmd {
	case "install", "update", "solve", "rescue", "audit", "maintain", "python-cleaner", "perl-cleaner",
		"uninstall", "unmerge", "remove", "depclean", "prune", "rebuild":
		return true
	}
	return false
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

// Dispatch preferences select foreground programs only for interactive e/v.
// "default" leaves the existing dispatch-conf.conf and environment choices intact.
func dispatchEditors(opts *dispatchconf.Options, flags *flag.FlagSet) error {
	editors := []struct {
		flag string
		pref preference
		dest *string
	}{
		{"editor", editorPref, &opts.Editor},
		{"merge-tool", mergeToolPref, &opts.MergeEditor},
	}
	explicit := explicitFlags(flags)
	var selected []preference
	for _, item := range editors {
		if !explicit[item.flag] {
			selected = append(selected, item.pref)
		}
	}
	rows, err := loadPreferences(selected...)
	if err != nil {
		return err
	}
	for _, item := range editors {
		value := flags.Lookup(item.flag).Value.String()
		if explicit[item.flag] {
			if err := item.pref.validate(value); err != nil {
				return fmt.Errorf("--%s: %w", item.flag, err)
			}
		} else {
			value, rows = rows[0].Value, rows[1:]
		}
		if value != item.pref.option.Default {
			*item.dest = value
		}
	}
	return nil
}
