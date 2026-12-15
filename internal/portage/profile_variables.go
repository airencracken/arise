package portage

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// PMS 5.2.4 and 5.3. A reference sees only earlier assignments. In
// particular, an undefined name must not pick up a later user setting.
var profileReference = regexp.MustCompile("\\$(?:[a-zA-Z][a-zA-Z0-9_]*|\\{[a-zA-Z][a-zA-Z0-9_]*\\})")

func (stack profileStack) applyDefaults(values map[string]string) {
	// A group can enter or leave either expansion list after its first
	// assignment. Keep both its ordinary value and its accumulated tokens.
	groups := expansionGroups(values)
	accumulated := map[string][]string{}
	for _, layer := range stack.Layers {
		for _, a := range layer.defaults {
			value := profileReference.ReplaceAllStringFunc(a.value, func(ref string) string {
				name := strings.Trim(ref, "${}")
				// Retain explicit USE disables for the resolver's IUSE defaults,
				// but substitutions see only the resulting enabled flags.
				if name == "USE" {
					return dropNegativeTokens(values[name])
				}
				return values[name]
			})
			key := a.key
			if incrementalVariables[key] {
				values[key] = mergeIncremental(values[key], value)
				if removalOnlyIncrementalVariables[key] {
					values[key] = dropNegativeTokens(values[key])
				}
			} else {
				accumulated[key] = append(accumulated[key], value)
				values[key] = value
				if groups[key] {
					values[key] = dropNegativeTokens(strings.Join(accumulated[key], " "))
				}
			}
			if key == "USE_EXPAND" || key == "USE_EXPAND_UNPREFIXED" {
				next := expansionGroups(values)
				for group, history := range accumulated {
					if next[group] == groups[group] {
						continue
					}
					values[group] = history[len(history)-1]
					if next[group] {
						values[group] = dropNegativeTokens(strings.Join(history, " "))
					}
				}
				groups = next
			}
		}
	}
}

func expansionGroups(values map[string]string) map[string]bool {
	groups := make(map[string]bool)
	for _, key := range []string{"USE_EXPAND", "USE_EXPAND_UNPREFIXED"} {
		for _, group := range strings.Fields(values[key]) {
			groups[group] = true
		}
	}
	return groups
}

// ImplicitIUSE lists the concrete profile declarations, including disabled
// flags. USE_EXPAND_IMPLICIT alone does not declare every possible suffix.
func (cfg *Config) ImplicitIUSE() []string {
	if cfg == nil {
		return nil
	}
	names := map[string]bool{}
	for _, flag := range strings.Fields(cfg.MakeConf["IUSE_IMPLICIT"]) {
		names[flag] = true
	}
	unprefixed := strings.Fields(cfg.MakeConf["USE_EXPAND_UNPREFIXED"])
	for _, group := range cfg.UseExpandImplicit {
		prefix := strings.ToLower(group) + "_"
		plain := slices.Contains(unprefixed, group)
		expand := slices.Contains(cfg.UseExpand, group)
		for _, value := range strings.Fields(cfg.MakeConf["USE_EXPAND_VALUES_"+group]) {
			if plain {
				names[value] = true
			}
			if expand {
				names[prefix+value] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func (cfg *Config) expandUse() {
	cfg.USE = appendUseExpand(cfg.USE, cfg.UseExpand, cfg.MakeConf)
	for _, group := range strings.Fields(cfg.MakeConf["USE_EXPAND_UNPREFIXED"]) {
		cfg.USE = append(cfg.USE, strings.Fields(cfg.MakeConf[group])...)
	}
}

// The resolver supplies the final USE selection. Project it back into the
// profile variables rather than leaking global settings into a single build.
func (cfg *Config) ProjectPackageUse(env map[string]string) {
	// Keep the list of groups paired with its projected values. A caller
	// using an already resolved configuration need not have profile files.
	if len(cfg.UseExpand) > 0 {
		env["USE_EXPAND"] = strings.Join(cfg.UseExpand, " ")
	}
	if len(cfg.UseExpandImplicit) > 0 {
		env["USE_EXPAND_IMPLICIT"] = strings.Join(cfg.UseExpandImplicit, " ")
	}
	if groups, ok := cfg.MakeConf["USE_EXPAND_UNPREFIXED"]; ok {
		env["USE_EXPAND_UNPREFIXED"] = groups
	}
	materializeUseExpandEnvironment(env, cfg.UseExpand)
	for _, group := range strings.Fields(cfg.MakeConf["USE_EXPAND_UNPREFIXED"]) {
		if group == "ARCH" {
			continue
		}
		var enabled []string
		domain := strings.Fields(cfg.MakeConf["USE_EXPAND_VALUES_"+group])
		if len(domain) == 0 {
			domain = strings.Fields(cfg.MakeConf[group])
		}
		for _, flag := range strings.Fields(env["USE"]) {
			if slices.Contains(domain, flag) {
				enabled = append(enabled, flag)
			}
		}
		env[group] = strings.Join(enabled, " ")
	}
	for _, key := range strings.Fields(cfg.MakeConf["ENV_UNSET"]) {
		delete(env, key)
	}
	for _, key := range []string{"IUSE_EFFECTIVE", "IUSE_REFERENCEABLE", "GZIP", "BZIP", "BZIP2", "CDPATH", "GREP_OPTIONS", "GREP_COLOR", "GLOBIGNORE"} {
		delete(env, key)
	}
}

// PMS 5.3.2 also passes through ordinary profile variables such as
// ac_cv_* and PYTHONDONTWRITEBYTECODE. Capture only profile assignments,
// before adding private make.conf settings or command overrides.
func (stack profileStack) environment(values map[string]string) map[string]string {
	env := map[string]string{}
	for _, layer := range stack.Layers {
		for _, assignment := range layer.defaults {
			key := assignment.key
			if isPackageExecutionEnvironmentVariable(key) {
				continue
			}
			switch key {
			case "IUSE_EFFECTIVE", "IUSE_REFERENCEABLE":
				continue
			case "IFS", "SHELLOPTS", "BASHOPTS", "BASH_ENV", "ENV", "GCONV_PATH", "LC_ALL", "POSIXLY_CORRECT":
				continue
			}
			if strings.HasPrefix(key, "LD_") || strings.HasPrefix(key, "SANDBOX_") || strings.HasPrefix(key, "BASH_") {
				continue
			}
			env[key] = values[key]
		}
	}
	return env
}
