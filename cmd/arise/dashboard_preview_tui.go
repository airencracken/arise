//go:build tui

package main

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Previews belong to a single list snapshot. Keep them out of the search
// corpus so visiting a row cannot change which rows match a query.
type deskPreview struct {
	request screenRequest
	cancel  context.CancelFunc
}

type previewResult struct {
	job  *deskPreview
	page deskPage
	err  error
}

func (p *deskPage) previewTarget() screenRequest {
	if r := p.current(); r != nil {
		switch r.next.name {
		case "versions", "profile-diff":
			return r.next
		}
	}
	return screenRequest{}
}

func (p *deskPage) cached(req screenRequest) *deskPage {
	for i := range p.recent {
		if p.recent[i].request == req {
			return &p.recent[i]
		}
	}
	return nil
}

func (m *dashboard) cancelPreview() {
	if m.pending != nil {
		m.pending.cancel()
		m.pending = nil
	}
}

// Wait briefly for key repeats to settle. Never keep an index reader open
// while the user reads the results, since it could block a concurrent sync.
func (m *dashboard) previewSelection() tea.Cmd {
	req := m.page.previewTarget()
	if m.pending != nil && m.pending.request == req {
		return nil
	}
	m.cancelPreview()
	if req.name == "" || m.page.cached(req) != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	inventory := m.page.inventory
	job := &deskPreview{req, cancel}
	m.pending = job
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(45 * time.Millisecond):
		}
		m.worker.Lock()
		defer m.worker.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		page, err := inventory.load(ctx, req)
		page.request = req
		page.refilter()
		return previewResult{job, page, err}
	}
}

func (m *dashboard) receivePreview(result previewResult) {
	p := &m.page
	if m.pending != result.job || result.job.request != p.previewTarget() {
		return
	}
	m.cancelPreview()
	page := result.page
	if result.err != nil {
		page.overview = "! " + result.err.Error() + "\nPress r to refresh."
	}
	// Bound retained recipe and profile source data, including large overlays.
	if len(p.recent) == 16 {
		p.recent = append(p.recent[:0], p.recent[1:]...)
	}
	p.recent = append(p.recent, page)
	p.reset()
}

func (p *deskPage) detailText(r *deskRow) string {
	req := p.previewTarget()
	if req.name == "" {
		return r.text
	}
	page := p.cached(req)
	if page == nil {
		return r.text + "\nReading details…"
	}
	if req.name == "versions" && len(page.rows) > 0 {
		description, rest, _ := strings.Cut(page.overview, "\n")
		return description + "\n" + r.text + "\n" + rest
	}
	return page.overview + "\n\n" + r.text
}
