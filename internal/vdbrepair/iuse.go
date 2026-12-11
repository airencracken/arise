package vdbrepair

import (
	"fmt"
	"strings"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/moveinst"
)

// A cache can supply missing declarations, never an installed USE selection.
// Keep existing declarations and defaults and reject conflicting evidence.
func extendIUse(action *moveinst.Action, installed, cached string) error {
	current, err := declarations(installed)
	if err != nil {
		return err
	}
	source, err := declarations(cached)
	if err != nil {
		return err
	}
	for flag, decl := range current {
		if source[flag] != decl {
			return fmt.Errorf("repository IUSE drops or changes %q", decl)
		}
	}
	var additions []string
	for _, decl := range strings.Fields(cached) {
		name := strings.TrimLeft(decl, "+-")
		if current[name] == "" {
			additions = append(additions, decl)
			current[name] = decl
		}
	}
	if len(additions) > 0 {
		action.Files["IUSE"] = strings.TrimRight(installed, " \t\r\n") + " " + strings.Join(additions, " ") + "\n"
		action.Reasons = append(action.Reasons, fmt.Sprintf("IUSE: restore %d repository declarations, preserve USE", len(additions)))
	}
	return nil
}

func declarations(raw string) (map[string]string, error) {
	flags := map[string]string{}
	for _, decl := range strings.Fields(raw) {
		name := decl
		if name[0] == '+' || name[0] == '-' {
			name = name[1:]
		}
		if !depstring.ValidUseName(name) || (flags[name] != "" && flags[name] != decl) {
			return nil, fmt.Errorf("invalid or conflicting IUSE declaration %.96q", decl)
		}
		flags[name] = decl
	}
	return flags, nil
}
