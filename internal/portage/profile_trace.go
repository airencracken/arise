package portage

import (
	"context"
	"fmt"
	"regexp"
)

type ProfileVariableStep struct {
	Source     ProfileSource `json:"source"`
	Expression string        `json:"expression"`
	Expanded   string        `json:"expanded"`
	Before     *string       `json:"before"`
	After      string        `json:"after"`
}

// ProfileVariableTrace describes one global setting. A missing value is
// distinct from an explicit empty assignment at every stage.
type ProfileVariableTrace struct {
	Schema     string                `json:"schema"`
	Name       string                `json:"name"`
	Path       string                `json:"profile_path"`
	Steps      []ProfileVariableStep `json:"steps"`
	Profile    *string               `json:"after_profile"`
	User       []string              `json:"make_conf_assignments"`
	Configured *string               `json:"before_command"`
	Command    []string              `json:"command_assignments"`
	Effective  *string               `json:"effective"`
}

var profileVariableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func ExplainProfileVariable(ctx context.Context, configRoot, selector, name string, environ []string) (ProfileVariableTrace, error) {
	trace := ProfileVariableTrace{Schema: "arise.profile-why.v1", Name: name, Steps: []ProfileVariableStep{}, User: []string{}, Command: []string{}}
	if !profileVariableName.MatchString(name) || selector == "" {
		return trace, fmt.Errorf("expected a variable name and profile selector")
	}
	cfg, err := effectiveConfigForProfile(ctx, configRoot, environ, profileInputs{selector: selector, trace: &trace})
	if err != nil {
		return trace, err
	}
	if cfg.ProfilePath == "" {
		return trace, fmt.Errorf("no active profile")
	}
	trace.Path = cfg.ProfilePath
	trace.Command = trace.assignments(cfg.commandEnvironment)
	trace.Effective = trace.value(cfg.MakeConf)
	return trace, nil
}

func (t *ProfileVariableTrace) value(values map[string]string) *string {
	value, ok := values[t.Name]
	if !ok {
		return nil
	}
	return &value
}

func (t *ProfileVariableTrace) assignments(layer []configAssignment) []string {
	values := []string{}
	for _, a := range layer {
		if a.key == t.Name {
			values = append(values, a.value)
		}
	}
	return values
}
