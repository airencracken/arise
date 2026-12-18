package main

import (
	"flag"
	"fmt"

	"github.com/airencracken/arise/internal/ariseconfig"
)

func historyOption(mode string) ariseconfig.Option {
	key := "history.format"
	if mode != "list" {
		key = "history." + mode + ".format"
	}
	return ariseconfig.Option{Key: key, Default: "default"}
}

func configuredHistoryFormat(mode string) (historyFormat, error) {
	options := []ariseconfig.Option{historyOption(mode)}
	if useSavedColor(explicitFlags(flag.CommandLine)) {
		options = append(options, colorPref.option)
	}
	settings, err := ariseconfig.Load(targetPrefix(), options...)
	if err != nil {
		return nil, err
	}
	format, err := preferenceHistoryFormat(settings[0], mode)
	if err == nil && format == nil && len(settings) > 1 {
		err = applySavedColor(settings[1])
	}
	return format, err
}

func preferenceHistoryFormat(s ariseconfig.Setting, mode string) (historyFormat, error) {
	format, err := parseHistoryFormat(s.Value, mode)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", s.Origin(), s.Key, err)
	}
	return format, nil
}
