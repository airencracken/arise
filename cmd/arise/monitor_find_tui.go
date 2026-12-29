//go:build tui

package main

import (
	"fmt"
	"strings"

	"github.com/airencracken/arise/internal/mergehistory"
)

type monitorFind struct {
	query string
	hits  []int
	hit   int
}

func (m *mergeMonitor) findKey(k string) {
	s := m.find
	switch k {
	case "esc":
		m.find = nil
	case "enter":
		if len(s.hits) > 0 {
			m.focusHit()
			m.find = nil
		} else if s.query == "" {
			m.find = nil
		}
	case "up", "ctrl+p":
		if n := len(s.hits); n > 0 {
			s.hit = (s.hit + n - 1) % n
		}
	case "down", "ctrl+n":
		if n := len(s.hits); n > 0 {
			s.hit = (s.hit + 1) % n
		}
	default:
		if editQuery(&s.query, k) {
			s.hit = 0
			m.findRows()
		}
	}
}

func (m *mergeMonitor) findRows() {
	s := m.find
	s.hits = s.hits[:0]
	if s.query == "" {
		return
	}
	q := strings.ToLower(s.query)
	match := func(i int, name, repo string) {
		if strings.Contains(strings.ToLower(name+"::"+repo), q) {
			s.hits = append(s.hits, i)
		}
	}
	if m.budget != nil {
		for i, r := range m.budget.rows {
			match(i, r.Package, r.Repository)
		}
	} else {
		for i, e := range m.frame.recent {
			match(i, e.CPV, e.Repository)
		}
	}
	s.hit = max(0, min(s.hit, len(s.hits)-1))
}

func (m *mergeMonitor) focusHit() {
	if s := m.find; len(s.hits) > 0 {
		if m.budget != nil {
			m.budget.cursor = s.hits[s.hit]
		} else {
			m.offset, m.history = s.hits[s.hit], true
		}
	}
}

// Preview hits on a copy. Esc leaves the live selection intact, including
// any repositioning caused by jobs that completed while typing.
func (m mergeMonitor) renderFind() string {
	s := m.find
	if m.budget != nil {
		b := *m.budget
		m.budget = &b
	}
	m.focusHit()
	m.find = nil
	count := fmt.Sprintf("%d/%d", s.hit+1, len(s.hits))
	if s.query == "" {
		count = "Completion"
	} else if len(s.hits) == 0 {
		count = "No match"
	}
	if m.budget != nil && s.query == "" {
		count = "Package"
	}
	lines := strings.Split(m.render(), "\n")
	lines[len(lines)-1] = m.searchLine(m.width, s.query, count+"  ↑/↓ Enter Esc")
	return terminalFrame(lines, m.width, m.height)
}

func sameCompletions(a, b []mergehistory.Event) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func completionIndex(entries []mergehistory.Event, old mergehistory.Event) int {
	for i, e := range entries {
		if e.CPV == old.CPV && e.Root == old.Root && e.Repository == old.Repository && e.FinishedAt.Equal(*old.FinishedAt) {
			return i
		}
	}
	return -1
}

// Preserve the highlighted search result when an incoming completion
// changes its rank or pushes it down the list.
func (m *mergeMonitor) findAnchor() func() {
	s := m.find
	if len(s.hits) == 0 {
		return nil
	}
	idx := s.hits[s.hit]
	if b := m.budget; b != nil {
		old := b.rows[idx]
		return func() {
			for i, j := range s.hits {
				r := b.rows[j]
				if r.Package == old.Package && r.Repository == old.Repository && r.Root == old.Root {
					s.hit = i
					return
				}
			}
		}
	}
	old := m.frame.recent[idx]
	return func() {
		target := completionIndex(m.frame.recent, old)
		for i, j := range s.hits {
			if j == target {
				s.hit = i
				return
			}
		}
	}
}
