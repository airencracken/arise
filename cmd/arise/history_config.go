package main

import (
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
	settings, err := ariseconfig.Load(targetPrefix(), historyOption(mode))
	if err != nil {
		return nil, err
	}
	return preferenceHistoryFormat(settings[0], mode)
}

func preferenceHistoryFormat(s ariseconfig.Setting, mode string) (historyFormat, error) {
	format, err := parseHistoryFormat(s.Value, mode)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", s.Origin(), s.Key, err)
	}
	return format, nil
}
