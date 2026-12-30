//go:build tui

package main

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/humansize"
)

type homeHealth struct {
	report          *healthReport
	cancel          context.CancelFunc
	summary, detail string
}

type healthReady struct {
	job    *homeHealth
	report healthReport
	err    error
}

// The doctor's read-only inventory owns its inputs and does not need the
// resolver lock. A quick visit to the tool list need not start a full scan.
func (m *dashboard) homeCheck() tea.Cmd {
	if m.loading || m.child != nil || m.page.request.name != "tui" || len(m.page.rows) == 0 {
		if m.health != nil {
			m.health.cancel()
			m.health = nil
		}
		return nil
	}
	if m.health != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	job := &homeHealth{cancel: cancel, summary: "Health loading…"}
	m.health = job
	m.page.body = nil
	paths := currentHealthPaths()
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(150 * time.Millisecond):
		}
		r, err := diagnoseHealth(ctx, paths)
		return healthReady{job, r, err}
	}
}

func (m *dashboard) receiveHealth(msg healthReady) {
	h := m.health
	if h == nil || msg.job != h {
		return
	}
	h.cancel()
	m.page.body = nil
	r := msg.report
	h.detail = "$ arise doctor health"
	if msg.err == nil {
		h.report = &r
	}
	switch {
	case msg.err != nil:
		h.summary = "Health check failed · r retry"
		h.detail = "! " + reportText(msg.err.Error()) + "\n" + h.detail
	case len(r.Findings) > 0:
		h.summary = reportCount(len(r.Findings), "finding") + " · " + reportCount(r.Records, "installed record")
		f := r.Findings[0]
		area := rescueAreas[f.Area]
		if area == "" {
			area = reportText(f.Area)
		}
		h.detail = "! " + area + "   " + reportText(f.Subject) + "\n" + reportText(f.Problem) + "\n$ " + reportText(f.Next)
		if !r.DependenciesChecked {
			h.detail += "\nDependencies unchecked"
		}
	case r.Status == "clear" && r.DependenciesChecked && r.Records > 0:
		h.summary = "Healthy · " + reportCount(r.Records, "installed record")
	default:
		h.summary = "Health unknown · r retry"
	}
	if r.WorkFree != nil {
		h.detail += "\nBuild space   " + humansize.Bytes(*r.WorkFree) + " free"
		if r.SerialOnly {
			h.detail += " · one build at a time"
		}
	}
}
