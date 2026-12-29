//go:build tui

package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/portage"
)

type flagDescriptions map[useEdit]string

// Resolve descriptions once per repository, off the input path. Missing
// profile files must never prevent inspecting or solving a plan.
func (m *explorer) Init() tea.Cmd {
	root := *portageConfigRoot
	keys := make(map[string][]useEdit)
	for _, group := range m.groups {
		for _, c := range group {
			keys[c.repo] = append(keys[c.repo], c.key)
		}
	}
	return func() tea.Msg {
		repos, err := portage.EffectiveRepositoryPolicyOrder(root)
		if err != nil {
			return flagDescriptions{}
		}
		return describeFlags(repos, keys)
	}
}

func describeFlags(repos []portage.RepoEntry, keys map[string][]useEdit) flagDescriptions {
	out := make(flagDescriptions)
	for repo, group := range keys {
		queries := make([]string, len(group))
		for i, key := range group {
			cp, _, _ := strings.Cut(key.atom, ":")
			queries[i] = cp + ":" + key.flag
		}
		rows, err := portage.UseDescriptions(repos, repo, queries)
		if err != nil {
			continue
		}
		for i, row := range rows {
			if row.Description != "" {
				out[group[i]] = reportText(row.Description)
			}
		}
	}
	return out
}

type flagPosition struct{ group, row int }

type flagSearch struct {
	searching  bool
	query      string
	origin     flagPosition
	fromDetail bool
	hits       []flagPosition
	hit        int
}

func (m *explorer) findChoices() {
	m.hit, m.hits = 0, m.hits[:0]
	m.group, m.row = m.origin.group, m.origin.row
	if m.query == "" {
		return
	}
	q := strings.ToLower(m.query)
	var partial, descriptions []flagPosition
	for i := range m.groups {
		g := (m.origin.group + i) % len(m.groups)
		pkg := strings.Contains(strings.ToLower(m.groups[g][0].key.atom), q)
		for j, c := range m.groups[g] {
			pos := flagPosition{g, j}
			name := strings.ToLower(c.key.flag)
			switch {
			case name == q:
				m.hits = append(m.hits, pos)
			case strings.Contains(name, q) || (pkg && j == 0):
				partial = append(partial, pos)
			case !pkg && strings.Contains(strings.ToLower(m.descriptions[c.key]), q):
				descriptions = append(descriptions, pos)
			}
		}
	}
	m.hits = append(m.hits, partial...)
	m.hits = append(m.hits, descriptions...)
	m.selectHit(0)
}

func (m *explorer) selectHit(step int) {
	if n := len(m.hits); n > 0 {
		m.hit = (m.hit + step + n) % n
		p := m.hits[m.hit]
		m.group, m.row, m.detail = p.group, p.row, false
	}
}

func (m *explorer) searchKey(k string) {
	switch k {
	case "esc":
		m.group, m.row, m.detail = m.origin.group, m.origin.row, m.fromDetail
		m.flagSearch = flagSearch{}
	case "enter":
		if len(m.hits) > 0 || m.query == "" {
			m.searching = false
		}
	case "up", "ctrl+p":
		m.selectHit(-1)
	case "down", "ctrl+n":
		m.selectHit(1)
	default:
		if editQuery(&m.query, k) {
			m.findChoices()
		}
	}
}

func (m *explorer) flagInfo() []string {
	if len(m.groups) == 0 {
		return []string{m.muted(" No flags in this plan. Try a single package."), ""}
	}
	c := m.groups[m.group][m.row]
	state := "off"
	if c.on {
		state = "on"
	}
	if v, ok := m.draft().use[c.key]; ok {
		state += " → " + map[bool]string{true: "on", false: "off"}[v]
	}
	if c.lock != "" {
		state += " · " + c.lock + " by profile"
	}
	prefix := " " + m.accent(reportText(c.key.flag)) + "  " + m.muted(state)
	desc := m.descriptions[c.key]
	if desc == "" {
		desc = "No description available."
	}
	text := prefix + "   " + desc
	parts := strings.Split(ansi.Wrap(text, m.width-1, ""), "\n")
	if len(parts) > 2 {
		parts[1] = strings.Join(parts[1:], " ")
	}
	if len(parts) < 2 {
		return []string{parts[0], ""}
	}
	return []string{parts[0], " " + parts[1]}
}
