package upgradehistory

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
)

type Change struct {
	Area    string `json:"area"`
	Subject string `json:"subject"`
	Kind    string `json:"kind"`
	Field   string `json:"field,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
}

type Report struct {
	Schema   string     `json:"schema"`
	Baseline *time.Time `json:"baseline,omitempty"`
	Changes  []Change   `json:"changes"`
	Next     string     `json:"next_check,omitempty"`
}

func EmptyReport() Report {
	return Report{Schema: "arise.changes.v1", Changes: []Change{}}
}

func Compare(old, current Snapshot) Report {
	r := EmptyReport()
	r.Baseline = &old.At
	r.diff("policy", old.Policy, current.Policy)
	r.diff("config", old.Config, current.Config)
	r.diff("world", old.World, current.World)
	r.diff("installed", old.Installed, current.Installed)
	r.diff("recipe", old.Recipes, current.Recipes)
	r.diff("news", old.News, current.News)
	if len(r.Changes) > 0 {
		r.Next = "arise -puDN @world"
	}
	return r
}

func keys[T any](a, b map[string]T) []string {
	all := make(map[string]struct{}, len(a)+len(b))
	for key := range a {
		all[key] = struct{}{}
	}
	for key := range b {
		all[key] = struct{}{}
	}
	return slices.Sorted(maps.Keys(all))
}

func (r *Report) diff(area string, a, b Rows) {
	for _, subject := range keys(a, b) {
		previous, was := a[subject]
		current, is := b[subject]
		change := Change{Area: area, Subject: subject}
		switch {
		case !was:
			change.Kind = "added"
			if area == "news" {
				change.After = current["title"]
			}
			r.Changes = append(r.Changes, change)
		case !is:
			change.Kind = "removed"
			r.Changes = append(r.Changes, change)
		default:
			if maps.Equal(previous, current) {
				continue
			}
			for _, field := range keys(previous, current) {
				if previous[field] == current[field] {
					continue
				}
				change.Kind, change.Field = "changed", field
				if field != "dependencies" && area != "config" {
					change.Before, change.After = previous[field], current[field]
				}
				r.Changes = append(r.Changes, change)
			}
		}
	}
}

// Compare the same repository scope on both sides even when a package
// has since been uninstalled. An install alone is not a new ebuild.
func (s Snapshot) PackageNames() (map[string]bool, error) {
	names := make(map[string]bool)
	for cpv := range s.Installed {
		cat, pn, _, err := atom.SplitCPV(cpv)
		if err != nil {
			return nil, err
		}
		names[cat+"/"+pn] = true
	}
	return names, nil
}

func (s *Snapshot) SetGlobalUse(before []string) {
	for _, flag := range before {
		if flag != "" {
			s.Policy["USE "+strings.TrimPrefix(flag, "-")] = Fields{"state": flag}
		}
	}
}
