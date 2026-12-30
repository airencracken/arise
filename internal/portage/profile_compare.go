package portage

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/gentooling"
)

type ProfileCandidate struct {
	Selector   string        `json:"selector"`
	Path       string        `json:"path"`
	Arch       string        `json:"architecture"`
	Status     string        `json:"status"`
	Deprecated bool          `json:"deprecated"`
	Selected   bool          `json:"selected"`
	Source     ProfileSource `json:"source"`
}

type ProfileCatalog struct {
	Schema      string             `json:"schema"`
	ActivePath  string             `json:"active_path"`
	ActiveError string             `json:"active_error,omitempty"`
	Arch        string             `json:"architecture"`
	All         bool               `json:"all_architectures"`
	Profiles    []ProfileCandidate `json:"profiles"`
}

func ListProfiles(ctx context.Context, configRoot string, all bool) (ProfileCatalog, error) {
	paths, err := profileInspectionPaths(configRoot)
	if err != nil {
		return ProfileCatalog{}, err
	}
	active, err := inspectProfile(ctx, paths, "active")
	var activeError string
	if err != nil {
		if ctx.Err() != nil {
			return ProfileCatalog{}, ctx.Err()
		}
		if !all {
			return ProfileCatalog{}, fmt.Errorf("%w. Try arise profile list --all to see advertised profiles", err)
		}
		// Catalog discovery can proceed without trusting a damaged selection.
		// Failures reading the repositories themselves still stop the listing.
		activeError = err.Error()
		active = ProfileReport{}
	}
	paths.ActiveProfile = ""
	catalog, err := gentooling.ListProfiles(ctx, paths, gentooling.ProfileListOptions{AllArchitectures: all, Architecture: active.side().Arch})
	if err != nil {
		return ProfileCatalog{}, err
	}
	result := ProfileCatalog{
		Schema: "arise.profile-catalog.v1", ActivePath: active.ActivePath, ActiveError: activeError, Arch: catalog.Architecture,
		All: catalog.AllArchitectures, Profiles: []ProfileCandidate{},
	}
	for _, candidate := range catalog.Profiles {
		result.Profiles = append(result.Profiles, ProfileCandidate{
			Selector: candidate.Selector, Path: candidate.Path, Arch: candidate.Architecture, Status: candidate.Status,
			Deprecated: candidate.Deprecated, Selected: candidate.Path == active.ActivePath,
			Source: ProfileSource{Path: candidate.Source.Path, Line: candidate.Source.Line},
		})
	}
	return result, nil
}

type ProfileDiffSide struct {
	Path        string   `json:"path"`
	Arch        string   `json:"architecture"`
	Layers      []string `json:"layers"`
	Unsupported []string `json:"unsupported_files"`
}

type ProfileDefaultChange struct {
	Name   string          `json:"name"`
	Kind   string          `json:"kind"`
	Before *ProfileDefault `json:"before"`
	After  *ProfileDefault `json:"after"`
}

type ProfilePolicyChange struct {
	Name          string                `json:"name"`
	Kind          string                `json:"kind"`
	Before        []string              `json:"before"`
	After         []string              `json:"after"`
	BeforeSources []ProfileContribution `json:"before_contributions"`
	AfterSources  []ProfileContribution `json:"after_contributions"`
}

type ProfileDiff struct {
	Schema   string                 `json:"schema"`
	Scope    string                 `json:"scope"`
	Before   ProfileDiffSide        `json:"before"`
	After    ProfileDiffSide        `json:"after"`
	Defaults []ProfileDefaultChange `json:"defaults"`
	Policies []ProfilePolicyChange  `json:"policies"`
}

func CompareProfiles(ctx context.Context, configRoot, before, after string) (ProfileDiff, error) {
	paths, err := profileInspectionPaths(configRoot)
	if err != nil {
		return ProfileDiff{}, err
	}
	left, err := inspectProfile(ctx, paths, before)
	if err != nil {
		return ProfileDiff{}, fmt.Errorf("before profile %q: %w", before, err)
	}
	right, err := inspectProfile(ctx, paths, after)
	if err != nil {
		return ProfileDiff{}, fmt.Errorf("after profile %q: %w", after, err)
	}
	result := ProfileDiff{Schema: "arise.profile-diff.v1", Scope: "profile", Before: left.side(), After: right.side(),
		Defaults: []ProfileDefaultChange{}, Policies: []ProfilePolicyChange{}}
	changes := make(map[string]ProfileDefaultChange)
	for i := range left.Defaults {
		d := &left.Defaults[i]
		changes[d.Name] = ProfileDefaultChange{Name: d.Name, Before: d}
	}
	for i := range right.Defaults {
		d := &right.Defaults[i]
		change := changes[d.Name]
		change.Name, change.After = d.Name, d
		changes[d.Name] = change
	}
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		change := changes[name]
		change.Kind = "value"
		if incrementalVariables[name] && name != "ACCEPT_LICENSE" {
			change.Kind = "tokens"
		}
		if change.Before == nil || change.After == nil || !change.equal() {
			result.Defaults = append(result.Defaults, change)
		}
	}
	// Both sides expose the same ordered policy sections, even when empty.
	for i, old := range left.Policies {
		current := right.Policies[i]
		a, b := old.normalized(), current.normalized()
		if !slices.Equal(a, b) {
			result.Policies = append(result.Policies, ProfilePolicyChange{
				Name: old.Name, Kind: old.Kind, Before: a, After: b,
				BeforeSources: old.Contributions, AfterSources: current.Contributions,
			})
		}
	}
	return result, nil
}

func (r *ProfileReport) side() ProfileDiffSide {
	side := ProfileDiffSide{Path: r.ActivePath, Unsupported: r.Unsupported}
	for _, l := range r.Layers {
		side.Layers = append(side.Layers, l.Path)
	}
	for _, d := range r.Defaults {
		if d.Name == "ARCH" {
			side.Arch = d.Value
		}
	}
	return side
}

func (c ProfileDefaultChange) equal() bool {
	if c.Kind != "tokens" {
		return c.Before.Value == c.After.Value
	}
	a, b := strings.Fields(c.Before.Value), strings.Fields(c.After.Value)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func (p ProfilePolicy) normalized() []string {
	values := append([]string{}, p.Values...)
	if p.Kind == "ordered_rules" {
		for i, v := range values {
			values[i] = strings.Join(strings.Fields(v), " ")
		}
		return values
	}
	slices.Sort(values)
	return slices.Compact(values)
}

// PreviewProfile applies the same local and invocation policy as a normal
// load, substituting only the advertised profile at the root of inheritance.
func PreviewProfile(ctx context.Context, configRoot, selector string, environ []string) (*Config, ProfileCandidate, error) {
	catalog, err := ListProfiles(ctx, configRoot, false)
	if err != nil {
		return nil, ProfileCandidate{}, err
	}
	for _, candidate := range catalog.Profiles {
		if candidate.Selector != selector {
			continue
		}
		// Local ARCH overrides must not disguise an incompatible profile.
		paths, err := profileInspectionPaths(configRoot)
		if err != nil {
			return nil, candidate, err
		}
		raw, err := inspectProfile(ctx, paths, selector)
		if err != nil {
			return nil, candidate, err
		}
		if raw.side().Arch != candidate.Arch {
			return nil, candidate, fmt.Errorf("profile %q declares ARCH=%q but advertises %s", selector, raw.side().Arch, candidate.Arch)
		}
		cfg, err := effectiveConfigForProfile(ctx, configRoot, environ, profileInputs{selector: selector})
		if err != nil {
			return nil, candidate, err
		}
		if cfg.ProfilePath != candidate.Path || candidate.Arch == "" || candidate.Arch != catalog.Arch || cfg.MakeConf["ARCH"] != candidate.Arch {
			return nil, candidate, fmt.Errorf("profile %q does not match its advertised path and architecture (%s)", selector, catalog.Arch)
		}
		return cfg, candidate, nil
	}
	return nil, ProfileCandidate{}, fmt.Errorf("choose a profile for %s from 'arise profile list', got %q", catalog.Arch, selector)
}
