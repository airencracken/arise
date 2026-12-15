package portage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/gentooling"
)

// ProfileReport describes profile contributions only. Local configuration,
// make.globals, the command environment and package IUSE are not inputs.
type ProfileReport struct {
	Schema      string               `json:"schema"`
	Scope       string               `json:"scope"`
	ActivePath  string               `json:"active_path"`
	Layers      []ProfileReportLayer `json:"layers"`
	Defaults    []ProfileDefault     `json:"defaults"`
	Policies    []ProfilePolicy      `json:"policies"`
	Unsupported []string             `json:"unsupported_files"`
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

// InspectProfile adapts explicit Arise repository discovery to the shared
// evaluator. The versioned CLI document remains an Arise presentation contract.
func InspectProfile(ctx context.Context, configRoot string) (ProfileReport, error) {
	paths, err := profileInspectionPaths(configRoot)
	if err != nil {
		return ProfileReport{}, err
	}
	return inspectProfile(ctx, paths, "active")
}

func inspectProfile(ctx context.Context, paths gentooling.SystemPaths, selector string) (ProfileReport, error) {
	inspection, err := gentooling.InspectProfile(ctx, paths, selector)
	if err != nil {
		return ProfileReport{}, err
	}
	report := ProfileReport{
		Schema: "arise.profile.v1", Scope: "profile", ActivePath: inspection.ActivePath,
		Layers: []ProfileReportLayer{}, Defaults: []ProfileDefault{}, Policies: []ProfilePolicy{},
		Unsupported: append([]string{}, inspection.Unsupported...),
	}
	parents := make(map[string][]string, len(inspection.Layers))
	for _, layer := range inspection.Layers {
		parents[layer.Path] = layer.Parents
	}
	order, err := expandedProfileOrder(inspection.ActivePath, parents, paths.Repositories)
	if err != nil {
		return ProfileReport{}, err
	}
	for _, path := range order {
		report.Layers = append(report.Layers, ProfileReportLayer{Path: path, Parents: append([]string{}, parents[path]...)})
	}
	for _, value := range inspection.Defaults {
		report.Defaults = append(report.Defaults, profileDefaultDocument(value))
	}
	for _, policy := range inspection.Policies {
		report.Policies = append(report.Policies, ProfilePolicy{
			Name: policy.Name, Kind: policy.Kind, Values: append([]string{}, policy.Values...),
			Contributions: profileContributionDocuments(policy.Contributions),
		})
	}
	if len(order) != len(parents) {
		report.replayContributions(inspection.Trace)
	}
	if err := report.stableDefaults(ctx); err != nil {
		return ProfileReport{}, err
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

func profileDefaultDocument(value gentooling.ProfileDefault) ProfileDefault {
	return ProfileDefault{Name: value.Name, Value: value.Value, Contributions: profileContributionDocuments(value.Contributions)}
}

func profileContributionDocuments(contributions []gentooling.ProfileContribution) []ProfileContribution {
	result := make([]ProfileContribution, 0, len(contributions))
	for _, value := range contributions {
		result = append(result, ProfileContribution{Value: value.Value, Source: ProfileSource{Path: value.Source.Path, Line: value.Source.Line}})
	}
	return result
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

func (r *ProfileReport) stableDefaults(ctx context.Context) error {
	global := ProfilePolicy{Name: "use.stable", Kind: "ordered_rules", Values: []string{}, Contributions: []ProfileContribution{}}
	local := ProfilePolicy{Name: "package.use.stable", Kind: "ordered_rules", Values: []string{}, Contributions: []ProfileContribution{}}
	for _, l := range r.Layers {
		if err := ctx.Err(); err != nil {
			return err
		}
		eapi, err := profileEAPI(l.Path)
		if err != nil {
			return err
		}
		if eapi != 9 {
			continue
		}
		for _, policy := range []*ProfilePolicy{&global, &local} {
			path := filepath.Join(l.Path, policy.Name)
			lines, err := readStableDefaults(path)
			if err != nil {
				return err
			}
			r.Unsupported = slices.DeleteFunc(r.Unsupported, func(value string) bool { return value == path })
			policy.Contributions = append(policy.Contributions, lines...)
			for _, line := range lines {
				policy.Values = append(policy.Values, line.Value)
			}
		}
	}
	r.Policies = append(r.Policies, global, local)
	return nil
}

// Re-evaluate the original expressions, including references to variables
// changed between visits. Reusing the first expansion would lose those changes.
func (r *ProfileReport) replayContributions(trace []gentooling.ProfileVariableStep) {
	steps := map[string][]gentooling.ProfileVariableStep{}
	for _, step := range trace {
		dir := filepath.Dir(step.Source.Path)
		steps[dir] = append(steps[dir], step)
	}
	values := map[string]string{}
	history := map[string][]ProfileContribution{}
	for _, layer := range r.Layers {
		for _, step := range steps[layer.Path] {
			value := expandLayerValue(step.Expression, values)
			if step.Incremental {
				value = mergeIncremental(values[step.Name], value)
			}
			values[step.Name] = value
			history[step.Name] = append(history[step.Name], ProfileContribution{Value: step.Expression, Source: ProfileSource(step.Source)})
		}
	}
	for i := range r.Defaults {
		d := &r.Defaults[i]
		d.Value = values[d.Name]
		d.Contributions = history[d.Name]
		if removalOnlyIncrementalVariables[d.Name] {
			d.Value = strings.Join(applyOrderedChanges(nil, strings.Fields(d.Value)), " ")
		}
	}
	for i := range r.Policies {
		r.Policies[i].replay(r.Layers)
	}
}

func (p *ProfilePolicy) replay(layers []ProfileReportLayer) {
	byDir := map[string][]ProfileContribution{}
	for _, c := range p.Contributions {
		dir := filepath.Dir(c.Source.Path)
		if filepath.Base(dir) == p.Name {
			dir = filepath.Dir(dir)
		}
		byDir[dir] = append(byDir[dir], c)
	}
	p.Contributions = []ProfileContribution{}
	p.Values = []string{}
	for _, layer := range layers {
		for _, c := range byDir[layer.Path] {
			p.Contributions = append(p.Contributions, c)
			value := c.Value
			if p.Name == "packages" {
				if !strings.HasPrefix(strings.TrimPrefix(value, "-"), "*") {
					continue
				}
				value = strings.Replace(value, "*", "", 1)
			}
			p.Values = append(p.Values, value)
		}
	}
	if p.Kind != "ordered_rules" {
		p.Values = append([]string{}, applyOrderedChanges(nil, p.Values)...)
	}
}
