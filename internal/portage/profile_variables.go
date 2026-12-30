package portage

import (
	"slices"
	"strings"

	"github.com/airencracken/gentooling"
)

func (stack profileStack) applyDefaults(values map[string]string) {
	stack.applyDefaultsTraced(values, nil)
}

func (stack profileStack) applyDefaultsTraced(values map[string]string, trace *ProfileVariableTrace) {
	defaults := gentooling.NewProfileDefaults(values)
	for _, layer := range stack.Layers {
		for _, a := range layer.defaults {
			if trace == nil || a.key != trace.Name {
				defaults.Assign(a.key, a.value)
				continue
			}
			before := trace.value(values)
			expanded := defaults.Assign(a.key, a.value)
			trace.Steps = append(trace.Steps, ProfileVariableStep{
				Source: a.source, Expression: a.value, Expanded: expanded, Before: before, After: values[a.key],
			})
		}
	}
}

// ImplicitIUSE lists the concrete profile declarations, including disabled
// flags. USE_EXPAND_IMPLICIT alone does not declare every possible suffix.
func (cfg *Config) ImplicitIUSE() []string {
	if cfg == nil {
		return nil
	}
	return (gentooling.EffectiveConfig{
		Variables: cfg.MakeConf, UseExpand: cfg.UseExpand, UseExpandImplicit: cfg.UseExpandImplicit,
	}).ImplicitIUSE()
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
	for key := range env {
		if gentooling.ExcludePhaseVariable(key) {
			delete(env, key)
		}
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
