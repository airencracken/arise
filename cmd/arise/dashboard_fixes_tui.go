//go:build tui

package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type pendingChoices struct {
	serial  uint64
	options []pendingOption
}

func (r *pendingReview) canSearch() bool {
	return r != nil && r.previewConflict && !r.interrupted && r.problem != "" && len(r.targets) > 0 && (r.stage == "install" || r.stage == useStage)
}

func pendingFixPage(report pendingFixes, serial uint64) deskPage {
	p := deskPage{title: "PENDING USE FIXES", summary: report.summary(), fixes: &pendingChoices{serial, report.Fixes}}
	scope := "\n\n# Checked together\n" + strings.Join(report.Targets, "\n")
	if len(report.Later) > 0 {
		scope += "\n\n# Separate removal review\n" + strings.Join(report.Later, "\n")
	}
	for i, f := range report.Fixes {
		text := "# " + f.Summary + "\n" + strings.Join(f.Changes, "\n") + "\n\n+ Verified together with no removals or downgrades"
		for _, warn := range f.Warnings {
			text += "\n! " + warn
		}
		text += "\n\n# Clears\n" + strings.ReplaceAll(report.Problem, " | ", "\n")
		for _, req := range f.Draft.Requests {
			if len(req.Use) > 0 {
				text += "\n\n# Draft for " + req.Target + "\n" + strings.Join(req.Use, "\n")
			}
		}
		p.add(fmt.Sprintf("Option %d  %s", i+1, f.Changes[0]), reportCount(f.Builds, "build"), text+scope)
	}
	for _, t := range report.Blocked {
		p.add(strings.Join(t.Changes, ", "), "blocked", "# Unverified trial\n"+strings.Join(t.Changes, "\n")+"\n\n"+t.details()+scope)
	}
	if len(p.rows) == 0 {
		p.add("No verified USE change", "review", report.Problem+scope)
	}
	return p
}

func (m *dashboard) tryPendingFix() tea.Cmd {
	p := &m.page
	if p.fixes == nil || p.fixes.serial != m.queue.serial || len(m.stack) == 0 || m.stack[len(m.stack)-1].request.name != "pending" {
		m.notice = "Pending changed. Return and check fixes again."
		return nil
	}
	if p.current() == nil || p.visible[p.cursor] >= len(p.fixes.options) {
		m.notice = "Only verified options can enter Pending."
		return nil
	}
	next, err := p.fixes.options[p.visible[p.cursor]].Draft.requests()
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	m.stack = m.stack[:len(m.stack)-1]
	m.page = deskPage{request: screenRequest{name: "pending"}}
	m.queue.record(next)
	// Never reuse a trial as an approval. Reopen current state and review
	// the entire edited queue through the regular Pending path.
	return m.refreshPending()
}
