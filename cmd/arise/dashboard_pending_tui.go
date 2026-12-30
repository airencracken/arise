//go:build tui

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/atom"
)

type pendingQueue struct {
	history   []pendingSet
	cursor    int
	serial    uint64
	cancel    context.CancelFunc
	reviewNow chan struct{}
	result    *pendingReview
	applying  bool
}

func (q *pendingQueue) label(n, w int) string {
	info := fmt.Sprintf("P %d pending", n)
	switch {
	case w < 65:
		return info
	case q.applying:
		return info + " · applying"
	case q.result == nil:
		return info + " · resolving"
	case q.result.problem != "":
		return info + " · blocked"
	case w >= 110:
		return info + " · " + q.result.summary()
	default:
		return info + " · " + reportCount(len(q.result.plan.Actions), "build") + " · " + reportCount(len(q.result.plan.Uninstall), "removal")
	}
}

func (q *pendingQueue) current() pendingSet {
	if len(q.history) == 0 {
		return nil
	}
	return q.history[q.cursor]
}

func (q *pendingQueue) replace(cp string, item pendingItem) {
	next := maps.Clone(q.current())
	if next == nil {
		next = pendingSet{}
	}
	if item.target == "" {
		delete(next, cp)
	} else {
		item.use = maps.Clone(item.use)
		next[cp] = item
	}
	q.record(next)
}

func (q *pendingQueue) record(next pendingSet) {
	if len(q.history) == 0 {
		q.history = []pendingSet{{}}
	}
	q.history = append(q.history[:q.cursor+1], next)
	q.cursor++
}

func (q *pendingQueue) invalidate() {
	q.reviewNow = nil
	if q.cancel != nil {
		q.cancel()
		q.cancel = nil
	}
	q.serial++
	q.result = nil
}

// Only the UI closes this channel. Opening Pending wakes the queued solve
// without cancelling work that has already passed the edit delay.
func (q *pendingQueue) expedite() {
	if q.reviewNow != nil {
		close(q.reviewNow)
		q.reviewNow = nil
	}
}

type pendingReady struct {
	serial uint64
	result *pendingReview
}
type pendingDone struct{ err error }

func (m *dashboard) stagePackage(k string) tea.Cmd {
	p := &m.page
	if p.request.name != "search" && p.request.name != "versions" {
		return m.activate(k)
	}
	row := p.current()
	if row == nil {
		return nil
	}
	if k == "-" && !row.local {
		m.notice = "This package is not installed."
		return nil
	}
	target := scopedPackage(row.name, p.request.flag)
	if p.request.name == "versions" {
		if k == "+" && !row.hasRecipe() {
			m.notice = "No indexed recipe for this version."
			return nil
		}
		target = row.id
	} else if versions := p.inventory[row.name]; k == "-" && len(versions) == 1 {
		target = versionTarget(row.name, versions[0].version, versions[0].repo)
	} else if k == "-" && len(versions) > 1 {
		m.notice = "Several versions are installed. Press Enter, then i to choose one version to remove."
		return nil
	}
	return m.stage(pendingItem{target: target, remove: k == "-"})
}

func (q *pendingQueue) draft(req screenRequest) useDraft {
	if req.name == "explore" {
		for _, item := range q.current() {
			if item.target == req.arg {
				return item.use
			}
		}
	}
	return nil
}

func (m *dashboard) stage(item pendingItem) tea.Cmd { return m.saveRequest(item, true) }

func (m *dashboard) saveRequest(item pendingItem, toggle bool) tea.Cmd {
	cp := item.target
	if !setName.MatchString(cp) {
		a, err := atom.ParsePackageAtom(cp)
		if err != nil || a.Category == "" || strings.HasPrefix(cp, "-") || strings.ContainsAny(cp, " \r\n\t") {
			m.notice = "Invalid package target."
			return nil
		}
		cp = a.CP()
	}
	if old, ok := m.queue.current()[cp]; ok && old.target == item.target && old.remove == item.remove && maps.Equal(old.use, item.use) {
		if !toggle {
			return nil
		}
		item = pendingItem{}
	}
	m.queue.replace(cp, item)
	if toggle {
		return m.schedulePending()
	}
	return m.refreshPending()
}

func (m *dashboard) refreshPending() tea.Cmd {
	cmd := m.schedulePending()
	m.queue.expedite()
	return cmd
}

func (m *dashboard) schedulePending() tea.Cmd {
	q := &m.queue
	q.invalidate()
	if m.page.request.name == "pending" {
		m.page = m.pendingPage()
	}
	set := q.current()
	if len(set) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	q.cancel = cancel
	id := q.serial
	reviewNow := make(chan struct{})
	q.reviewNow = reviewNow
	return func() tea.Msg {
		select {
		case <-reviewNow:
		case <-time.After(120 * time.Millisecond):
		case <-ctx.Done():
			return nil
		}
		m.worker.Lock()
		defer m.worker.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		result := &pendingReview{}
		if err := result.preview(ctx, set); err != nil {
			result.problem = err.Error()
		}
		return pendingReady{id, result}
	}
}

func (m *dashboard) quitDashboard() tea.Cmd {
	if len(m.queue.current()) > 0 {
		m.help = false
		m.confirm = &screenRequest{name: "discard"}
		return nil
	}
	return tea.Quit
}

func (m *dashboard) pendingToggle() {
	if m.page.request.name == "pending" {
		if n := len(m.stack); n > 0 {
			m.page = m.stack[n-1]
			m.stack = m.stack[:n-1]
		}
		return
	}
	m.cancelPreview()
	m.queue.expedite()
	m.stack = append(m.stack, m.page)
	m.page = m.pendingPage()
}

func (m *dashboard) pendingKey(k string) tea.Cmd {
	q := &m.queue
	switch k {
	case "P":
		if m.page.request.name == "pending" && len(m.stack) == 0 {
			m.page = deskPage{}
			return m.open(screenRequest{name: "tui"})
		}
		m.pendingToggle()
	case "U", "Y":
		next := q.cursor - 1
		if k == "Y" {
			next = q.cursor + 1
		}
		if next >= 0 && next < len(q.history) {
			q.cursor = next
			return m.schedulePending()
		}
	case "n", "N":
		if !m.page.nextConcern(k == "N") {
			m.notice = "No warnings or removals in this view."
		}
	case "D":
		if len(q.current()) == 0 {
			m.notice = "Stage requests or open a draft first."
			return nil
		}
		m.promptDraft(false)
		if m.prompt != nil {
			m.prompt.compare = true
		}
	case "o", "w":
		m.promptDraft(k == "w")
	case "d":
		return m.compareRequest()
	case "e":
		return m.editRequest()
	case "f":
		if !q.result.canSearch() || m.page.filter != "" {
			m.notice = "Open an unfiltered, blocked install or update review first."
			return nil
		}
		return m.open(screenRequest{name: "pending-fixes"})
	case "x":
		if r := m.page.current(); r != nil && r.id != "" {
			q.replace(r.id, pendingItem{})
			return m.schedulePending()
		}
	case "r":
		return m.refreshPending()
	case "A":
		if err := m.canApplyPending(); err != nil {
			m.notice = err.Error()
			return nil
		}
		m.confirm = &screenRequest{name: "pending", arg: q.result.stage}
	}
	return nil
}

func (m *dashboard) editRequest() tea.Cmd {
	set := m.queue.current()
	var item pendingItem
	if row := m.page.current(); row != nil {
		item = set[row.id]
	}
	if item.target == "" && len(set) == 1 {
		for _, only := range set {
			item = only
		}
	}
	if item.target == "" || item.remove {
		m.notice = "Select an install or update request at the top of Pending to edit USE flags."
		return nil
	}
	return m.open(screenRequest{name: "explore", arg: item.target})
}

func (p *deskPage) nextConcern(reverse bool) bool {
	step := 1
	if reverse {
		step = -1
	}
	for n := 1; n <= len(p.visible); n++ {
		i := (p.cursor + n*step + len(p.visible)) % len(p.visible)
		switch p.rows[p.visible[i]].tag {
		case "blocked", "warning", "uninstall", "remove":
			p.cursor = i
			p.focus = false
			p.reset()
			return true
		}
	}
	return false
}

func allowPendingWrites() bool {
	return allowDashboardWrites() && os.Geteuid() == 0 && *vdbDir == "/var/db/pkg" && *worldFile == "/var/lib/portage/world"
}

func (m *dashboard) canApplyPending() error {
	if m.page.filter != "" || m.page.search {
		return fmt.Errorf("Clear the search with Esc to review the full plan before applying.")
	}
	if !allowPendingWrites() {
		return fmt.Errorf("Review only. Applying requires root on the live system without --pretend.")
	}
	r := m.queue.result
	if m.width < 42 || m.height < 13 || m.page.request.name != "pending" || r == nil || r.problem != "" || r.stage == "" || r.digest == "" || m.queue.applying {
		return fmt.Errorf("Wait for a verified review before applying.")
	}
	return nil
}

func (m *dashboard) applyPending(stage string) tea.Cmd {
	if err := m.canApplyPending(); err != nil {
		m.notice = err.Error()
		return nil
	}
	r := m.queue.result
	if stage != r.stage {
		return nil
	}
	m.queue.applying = true
	if stage == useStage {
		return func() tea.Msg { return pendingDone{r.publishUse(m.ctx)} }
	}
	cmd := r.command(m.ctx, "--approve-plan-sha256="+r.digest)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return pendingDone{err} })
}

func (m *dashboard) finishPending(err error) tea.Cmd {
	q := &m.queue
	q.applying = false
	if err != nil {
		r := q.result
		var exit *exec.ExitError
		switch {
		case r.stage == useStage:
			r.problem = "Check " + r.file + " before refreshing with r. " + err.Error()
		case r.stage == "install" && errors.As(err, &exit) && exit.ExitCode() == 130:
			// The installer can use a private checkpoint when another
			// operation owns the default path. Never guess which to resume.
			r.interrupted = true
			r.problem = "Earlier packages may have committed. Check arise recover status first.\n\n" +
				"If the installer reported a checkpoint, use its path from the terminal output to preview remaining work.\n" +
				"arise --resume-file PATH --pretend --resume\n\n" +
				"Pressing r creates a new plan. It does not resume the checkpoint."
		default:
			r.problem = "Stage failed. Check arise recover status before refreshing with r. " + err.Error()
		}
		m.stack = nil
		q.result.digest = ""
		m.page = m.pendingPage()
		return nil
	}
	stage := q.result.stage
	left := pendingSet{}
	for cp, item := range q.current() {
		if stage == useStage {
			item.use = nil
			left[cp] = item
		} else if stage == "install" && item.remove {
			left[cp] = item
		}
	}
	q.history = []pendingSet{left}
	q.cursor = 0
	// Cached package previews describe the state before the transaction.
	m.stack = nil
	cmd := m.refreshPending()
	if len(left) == 0 {
		m.notice = "Completed " + stage + ". Press P for home."
	} else {
		m.notice = "Completed " + stage + ". Review the next stage, then press A to apply."
	}
	return cmd
}

func (m *dashboard) pendingPage() deskPage {
	p := deskPage{title: "PENDING CHANGES", request: screenRequest{name: "pending"}}

	set, r := m.queue.current(), m.queue.result
	if len(set) == 0 {
		p.summary = "Nothing staged. o opens a draft. P returns to browsing."
		p.add("Stage packages", "help", "In Packages, press + to install or - to remove. In a build preview, P stages the target and USE edits.")
		p.refilter()
		return p
	}
	p.summary = "Resolving staged requests…"
	for _, cp := range slices.Sorted(maps.Keys(set)) {
		item := set[cp]
		label := "install"
		if item.remove {
			label = "remove"
		}
		if setName.MatchString(item.target) {
			label = "update"
		}
		row := p.add(item.target, label, "# Staged request\n"+label+" "+item.target+"\n"+strings.Join(item.use.lines(), "\n")+"\n\nx removes this request from Pending.")
		row.id = cp
		if !item.remove {
			row.text += "\ne reopens this USE draft. d compares builds without this request."
		}
	}
	if r == nil {
		p.refilter()
		return p
	}
	if r.problem != "" {
		p.summary = "Blocked · Edit requests or refresh with r"
		if r.interrupted {
			p.summary = "Install interrupted · Check recovery"
		}
		text := r.problem
		if r.canSearch() {
			text += "\n\nPress f to compare USE fixes across all install and update requests."
		}
		p.add("Cannot proceed", "blocked", text)
		p.refilter()
		p.cursor = len(p.visible) - 1
		return p
	}
	p.summary = r.summary()
	p.add("Review "+r.stage, "next", r.details())
	for _, w := range r.warnings {
		p.add("Warning", "warning", w)
	}
	for i, a := range slices.Concat(r.plan.Actions, r.plan.Uninstall) {
		text := fmt.Sprintf("%s %s:%s::%s\n%s", a.Action, a.CPV, a.Slot, a.Repository, a.Reason)
		if i < len(r.cost.costs) {
			text += "\n\n" + r.cost.costs[i].details()
		}
		if len(a.UseEnabled)+len(a.UseDisabled) > 0 {
			text += "\n\nUSE enabled   " + strings.Join(a.UseEnabled, " ") + "\nUSE disabled   " + strings.Join(a.UseDisabled, " ")
		}
		p.add(a.CPV, a.Action, text)
	}
	p.refilter()
	p.cursor = len(set)
	return p
}
