package portage

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/gentooling"
)

// ProfileReport describes profile contributions only. Local configuration,
// make.globals, the command environment and package IUSE are not inputs.
type ProfileReport struct {
	Deprecation *ProfileDeprecation  `json:"deprecation,omitempty"`
	Schema      string               `json:"schema"`
	Scope       string               `json:"scope"`
	ActivePath  string               `json:"active_path"`
	Layers      []ProfileReportLayer `json:"layers"`
	Defaults    []ProfileDefault     `json:"defaults"`
	Policies    []ProfilePolicy      `json:"policies"`
	Unsupported []string             `json:"unsupported_files"`
}

type ProfileDeprecation struct {
	Replacement string `json:"replacement"`
	Message     string `json:"message"`
}

// PMS 5.2.3. Only the selected profile can deprecate itself. The
// replacement is advisory text, never a path to follow automatically.
func profileDeprecation(dir string) (*ProfileDeprecation, error) {
	path := filepath.Join(dir, "deprecated")
	fi, err := configInputStat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid profile file %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	replacement, message, _ := strings.Cut(string(data), "\n")
	return &ProfileDeprecation{Replacement: replacement, Message: strings.TrimSuffix(message, "\n")}, nil
}

type ProfileReportLayer struct {
	Path    string   `json:"path"`
	Parents []string `json:"parent_references"`
}

type ProfileSource struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

type ProfileContribution struct {
	Value  string        `json:"value"`
	Source ProfileSource `json:"source"`
}

type ProfileDefault struct {
	Name          string                `json:"name"`
	Value         string                `json:"value"`
	Contributions []ProfileContribution `json:"contributions"`
}

type ProfilePolicy struct {
	Name          string                `json:"name"`
	Kind          string                `json:"kind"`
	Values        []string              `json:"values"`
	Contributions []ProfileContribution `json:"contributions"`
}

// InspectProfile reports the same ordered profile inputs used by the resolver.
func InspectProfile(ctx context.Context, configRoot string) (ProfileReport, error) {
	paths, err := profileInspectionPaths(configRoot)
	if err != nil {
		return ProfileReport{}, err
	}
	return inspectProfile(ctx, paths, "active")
}

func inspectProfile(ctx context.Context, paths gentooling.SystemPaths, selector string) (ProfileReport, error) {
	stack, err := readProfileStack(ctx, paths, selector)
	if err != nil {
		return ProfileReport{}, err
	}
	report := ProfileReport{Schema: "arise.profile.v1", Scope: "profile", ActivePath: stack.ActivePath,
		Layers: []ProfileReportLayer{}, Defaults: []ProfileDefault{}, Policies: []ProfilePolicy{}, Unsupported: []string{}}
	report.Deprecation, err = profileDeprecation(stack.ActivePath)
	if err != nil {
		return ProfileReport{}, err
	}
	values := map[string]string{}
	stack.applyDefaults(values)
	history := map[string][]ProfileContribution{}
	for _, l := range stack.Layers {
		report.Layers = append(report.Layers, ProfileReportLayer{Path: l.path, Parents: append([]string{}, l.parents...)})
		report.Unsupported = append(report.Unsupported, l.unsupported...)
		for _, a := range l.defaults {
			history[a.key] = append(history[a.key], ProfileContribution{Value: a.value, Source: a.source})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		report.Defaults = append(report.Defaults, ProfileDefault{Name: key, Value: values[key], Contributions: history[key]})
	}
	for _, name := range policyNames {
		policy := ProfilePolicy{Name: name, Kind: "effective", Values: []string{}, Contributions: []ProfileContribution{}}
		if strings.HasPrefix(name, "package.use") || name == "use.stable" {
			policy.Kind = "ordered_rules"
		}
		for _, l := range stack.Layers {
			policy.Contributions = append(policy.Contributions, l.files[name]...)
			policy.Values = append(policy.Values, l.values(name)...)
		}
		if strings.HasPrefix(name, "package.use") {
			policy.Values = gentooling.StackProfileLines([][]string{policy.Values}, func(s string) string { return s })[0]
		} else if name == "package.mask" || name == "package.unmask" {
			policy.Values = applyAtomChanges(nil, policy.Values)
		} else if policy.Kind == "effective" {
			policy.Values = append([]string{}, applyOrderedChanges(nil, policy.Values)...)
		}
		report.Policies = append(report.Policies, policy)
	}
	return report, nil
}

func profileInspectionPaths(configRoot string) (gentooling.SystemPaths, error) {
	repositories, err := EffectiveRepositoryPolicyOrder(configRoot)
	if err != nil {
		return gentooling.SystemPaths{}, err
	}
	paths := gentooling.SystemPaths{ActiveProfile: filepath.Join(configRoot, "make.profile")}
	for _, repository := range repositories {
		if repository.Name != "" && repository.Location != "" {
			paths.Repositories = append(paths.Repositories, gentooling.RepositoryPath{Name: repository.Name, Path: repository.Location})
		}
	}
	return paths, nil
}

func profileLines(path string) ([]ProfileContribution, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lines []ProfileContribution
	for i, raw := range strings.Split(string(data), "\n") {
		text := strings.TrimSpace(raw)
		if text != "" && !strings.HasPrefix(text, "#") {
			lines = append(lines, ProfileContribution{Value: text, Source: ProfileSource{Path: path, Line: i + 1}})
		}
	}
	return lines, nil
}
