//go:build tui

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling/mergehistory"
	"golang.org/x/term"
)

const dashboardStatus = "Dashboard enabled. Try arise --pretend tui to review changes."

type screenRequest struct{ name, arg, flag string }
type deskRow struct {
	id              string
	name, tag, text string
	local           bool
	diff            []configPair
	next            screenRequest
	extra           []deskAction
}
type deskAction struct {
	key, label string
	target     screenRequest
}
type deskPage struct {
	retention                *cleanupRetention
	fixes                    *pendingChoices
	inventory                deskInventory
	newsUnknown              bool
	ranked                   []int
	pinned                   int
	order                    deskOrder
	columns                  []sortColumn
	builds                   map[string]vdb.Package
	comparison               *diffLayout
	overview                 string
	recent                   []deskPage
	column                   string
	draft                    *deskDraft
	title, summary           string
	rows                     []deskRow
	request                  screenRequest
	filter, original         string
	visible                  []int
	cursor, scroll, limit    int
	focus, search, localOnly bool
	before                   int
	body                     []string
	bodyWidth                int
}

func (p *deskPage) add(name, tag, text string, next ...screenRequest) *deskRow {
	r := deskRow{name: name, tag: tag, text: text}
	if len(next) > 0 {
		r.next = next[0]
	}
	p.rows = append(p.rows, r)
	return &p.rows[len(p.rows)-1]
}
func (r *deskRow) action(key, label string, target screenRequest) {
	r.extra = append(r.extra, deskAction{key, label, target})
}
func (p *deskPage) current() *deskRow {
	if len(p.visible) == 0 {
		return nil
	}
	return &p.rows[p.visible[p.cursor]]
}
func (p *deskPage) scopeLabel() string {
	switch p.request.name {
	case "search", "versions":
		return "installed"
	case "binaries", "binary-check":
		return "candidates"
	case "overlays":
		return "local"
	case "news":
		if !p.newsUnknown {
			return "current"
		}
	}
	return ""
}

func (p *deskPage) refilterKeeping(selected *deskRow) {
	p.refilter()
	if selected != nil {
		for i, idx := range p.visible {
			if p.rows[idx].id == selected.id && p.rows[idx].name == selected.name && p.rows[idx].next == selected.next {
				p.cursor = i
				break
			}
		}
	}
}

func (p *deskPage) refilter() {
	p.visible = p.visible[:0]
	q := strings.ToLower(p.filter)
	var buckets [4][]int
	for i := range p.rows {
		if p.ranked != nil {
			i = p.ranked[i]
		}
		r := &p.rows[i]
		if p.localOnly && !r.local {
			continue
		}
		if q == "" {
			p.visible = append(p.visible, i)
			continue
		}
		name := strings.ToLower(r.name)
		if p.ranked != nil {
			if strings.Contains(name, q) || p.request.name != "search" && (strings.Contains(strings.ToLower(r.tag), q) || strings.Contains(strings.ToLower(r.text), q)) {
				p.visible = append(p.visible, i)
			}
			continue
		}
		_, suffix, _ := strings.Cut(name, "/")
		switch {
		case name == q || suffix == q:
			buckets[0] = append(buckets[0], i)
		case strings.HasPrefix(name, q) || strings.HasPrefix(suffix, q):
			buckets[1] = append(buckets[1], i)
		case strings.Contains(name, q):
			buckets[2] = append(buckets[2], i)
		case p.request.name == "search":
			// Package search matches names, independent of the displayed metadata.
			continue
		case strings.Contains(strings.ToLower(r.tag), q) || strings.Contains(strings.ToLower(r.text), q):
			buckets[3] = append(buckets[3], i)
		}
	}
	for _, matches := range buckets {
		p.visible = append(p.visible, matches...)
	}
	p.cursor = 0
	p.reset()
}
func (p *deskPage) reset() { p.body = nil; p.comparison = nil; p.scroll = 0; p.limit = 0 }

type deskLoaded struct {
	catalog  *overlayCatalog
	id       int
	page     deskPage
	err      error
	explorer *explorer
}
type dashboard struct {
	queue   pendingQueue
	prompt  *draftPrompt
	health  *homeHealth
	menu    *deskMenu
	mouse   bool
	catalog *overlayCatalog
	pending *deskPreview
	terminalTheme
	ctx           context.Context
	width, height int
	page          deskPage
	stack         []deskPage
	loading, help bool
	notice        string
	cancel        context.CancelFunc
	id            int
	child         tea.Model
	worker        sync.Mutex
	confirm       *screenRequest
}

func dashboardRequest(cmd string, args []string) (screenRequest, error) {
	if cmd == "rescue" && slices.Equal(args, []string{"bootstrap-plan", "@world", "--tui"}) {
		return screenRequest{name: "bootstrap-plan"}, nil
	}
	if cmd == "doctor" && len(args) == 2 {
		for i, arg := range args {
			if systemArea(arg) && args[1-i] == "--tui" {
				return screenRequest{name: "doctor", arg: arg}, nil
			}
		}
	}
	r := screenRequest{name: cmd}
	if cmd == "audit" {
		if len(args) < 2 || args[1] != "--tui" || (args[0] != "plan" && args[0] != "binary") {
			return r, fmt.Errorf("use arise audit plan --tui or arise audit binary --tui NAME")
		}
		var message strings.Builder
		review, _ := parseBinaryReview(args[0], args[2:], &message)
		if review == nil {
			return r, fmt.Errorf("%s", strings.TrimSpace(message.String()))
		}
		if review.machine {
			return r, fmt.Errorf("choose either --json or --tui")
		}
		r.name = "binaries"
		if args[0] == "binary" {
			r.name = "binary-check"
		}
		r.arg = strings.Join(args[2:], "\x00")
		return r, nil
	}
	if cmd == "tui" && len(args) == 0 {
		return r, nil
	}
	if cmd != "tui" && len(args) > 0 && args[0] == "--tui" {
		if cmd == "bugs" {
			q, machine, err := parseBugs(args[1:])
			if err != nil {
				return r, err
			}
			if machine {
				return r, fmt.Errorf("choose either --json or --tui")
			}
			if q.All {
				r.flag = "all"
			}
			r.arg = strings.Join(args[1:], "\x00")
			return r, nil
		}
		if cmd == "slots" && len(args) == 3 && args[1] == "--retire" {
			return screenRequest{name: "retirement", arg: args[2]}, nil
		}
		if cmd == "draft" && len(args) == 3 && args[1] != "" {
			return screenRequest{name: "compare", flag: args[1], arg: args[2]}, nil
		}
		if (cmd == "solve" || cmd == "insights") && len(args) > 1 {
			r.arg = strings.Join(args[1:], "\x00")
			return r, nil
		}
		if len(args) == 1 && cmd != "why" && cmd != "draft" {
			return r, nil
		}
		if len(args) == 2 && (cmd == "why" || cmd == "commands" || cmd == "libraries" || cmd == "alternatives" || cmd == "use" || cmd == "sets" || cmd == "slots" || cmd == "overlays" || cmd == "search" || cmd == "depclean") && !strings.HasPrefix(args[1], "-") {
			r.arg = args[1]
			return r, nil
		}
	}
	return r, fmt.Errorf("unexpected arguments. Try 'arise help %s'", cmd)
}
func runDashboard(ctx context.Context, cmd string, args []string) int {
	if targetPrefix() != "" {
		return prefixReview(ctx, cmd, args)
	}
	req, err := dashboardRequest(cmd, args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *jsonOutput || *searchJSON || graphFormat != "" || *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" || *resume || *autoUnmaskW || *nodeps {
		fmt.Fprintln(os.Stderr, "Choose an interactive view without JSON, graph output, approvals, or transaction options.")
		return 2
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "The interactive view requires a terminal on stdin and stdout.")
		return 2
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := &dashboard{ctx: ctx, width: 80, height: 24, terminalTheme: preferredTheme(), page: deskPage{request: req}}
	defer m.queue.invalidate()
	_, err = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	if err == nil {
		if e, ok := m.child.(*explorer); ok && e.export != "" {
			err = exportOrder(os.Stdout, e.export, e.next)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tui:", err)
		return 1
	}
	return 0
}

func (m *dashboard) Init() tea.Cmd { return m.open(m.page.request) }
func (m *dashboard) stop() {
	m.cancelPreview()
	if m.cancel != nil {
		m.cancel()
	}
	m.id++
	m.loading = false
	m.child = nil
}
func (m *dashboard) open(req screenRequest) tea.Cmd {
	return m.load(req, false)
}
func (m *dashboard) load(req screenRequest, fetch bool) tea.Cmd {
	var order deskOrder
	if m.page.request == req {
		order = m.page.order
	}
	return m.loadOrdered(req, fetch, order)
}

func (m *dashboard) loadOrdered(req screenRequest, fetch bool, order deskOrder) tea.Cmd {
	catalog := m.catalog
	inventory := m.page.inventory
	draft := m.queue.draft(req)
	set := m.queue.current()
	serial := m.queue.serial
	var snapshot *deskPage
	// Reuse the completed home scan only for the initial drill-down.
	// An explicit refresh in System health always reads the current root.
	var health *healthReport
	if req.name == "doctor" && req.arg == "" && m.page.request.name == "tui" && m.health != nil {
		health = m.health.report
	}
	if m.page.request == req && order != m.page.order {
		page := m.page
		page.columns = slices.Clone(page.columns)
		page.visible = nil
		page.recent = nil
		snapshot = &page
	}
	m.stop()
	m.notice = ""
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	if req.name == "history" {
		m.child = &mergeMonitor{ctx: ctx, terminalTheme: m.terminalTheme, width: m.width, height: m.height, source: &monitorSource{proc: "/proc", logs: []string{*emergeLog}, opts: mergehistory.EstimateOptions{Details: true}}}
		return m.wrap(m.child.Init())
	}
	m.loading = true
	id := m.id
	return func() tea.Msg {
		// Several readers share resolver caches. Serialize loads even if the
		// previous page hasn't observed cancellation yet.
		m.worker.Lock()
		defer m.worker.Unlock()
		out := deskLoaded{id: id}
		if ctx.Err() != nil {
			return nil
		}
		if req.name == "explore" {
			out.explorer, out.err = deskExplore(ctx, req, draft)
		} else {
			if snapshot != nil {
				out.page = *snapshot
			} else if health != nil {
				out.page = healthPage(*health)
			} else if req.name == "pending-fixes" {
				report, err := searchPending(ctx, set)
				out.err = err
				if err == nil {
					out.page = pendingFixPage(report, serial)
				}
			} else if req.name == "compare" {
				out.page, out.err = comparePage(ctx, set, req)
			} else if req.name == "decision" {
				out.page, out.err = decisionPage(ctx, set, req.arg)
			} else if req.name == "overlays" {
				if fetch {
					catalog, out.err = fetchOverlayCatalog(ctx)
					if out.err != nil {
						return out
					}
					out.catalog = catalog
				}
				out.page, out.err = deskOverlays(ctx, catalog, req.flag)
			} else {
				out.page, out.err = inventory.load(ctx, req)
			}
			out.page.request = req
			switch req.name {
			case "search", "overlays", "commands", "libraries", "alternatives", "use":
				out.page.filter = req.arg
			}
			out.page.order = order
			if out.err == nil {
				out.err = out.page.prepareOrder(ctx)
			}
			out.page.applyOrder()
			out.page.refilter()
		}
		return out
	}
}

type deskChild struct {
	id  int
	msg tea.Msg
}

func (m *dashboard) wrap(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	id := m.id
	return func() tea.Msg {
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			return msg
		}
		return deskChild{id, msg}
	}
}
func (m *dashboard) accept(r deskLoaded) tea.Cmd {
	if r.id != m.id {
		return nil
	}
	m.loading = false
	if r.err != nil {
		m.notice = r.err.Error()
		if m.page.title == "" {
			m.page.title = strings.ToUpper(m.page.request.name)
			m.page.summary = "Could not open view"
		}
		return nil
	}
	if r.explorer != nil {
		e := r.explorer
		e.width, e.height, e.terminalTheme = m.width, m.height, m.terminalTheme
		e.embedded = true
		m.child = e
		return m.wrap(e.Init())
	}
	if r.page.request.name == "why" {
		var trail []string
		for _, prior := range append(slices.Clone(m.stack), m.page) {
			if prior.request.name == "why" && prior.request != r.page.request {
				trail = append(trail, strings.TrimPrefix(prior.request.arg, "="))
			}
		}
		r.page.summary = strings.Join(append(trail, strings.TrimPrefix(r.page.request.arg, "=")), " → ")
	}
	if m.page.title != "" && m.page.request != r.page.request {
		m.stack = append(m.stack, m.page)
	} else if m.page.title != "" && m.page.sortable() {
		r.page.filter = m.page.filter
		if r.page.scopeLabel() != "" && !m.page.newsUnknown {
			r.page.localOnly = m.page.localOnly
		}
		if m.page.order == r.page.order {
			r.page.refilterKeeping(m.page.current())
		} else {
			r.page.refilter()
		}
	}
	if r.catalog != nil {
		m.catalog = r.catalog
	}
	m.page = r.page
	return nil
}
func (m *dashboard) childUpdate(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "P" {
		if e, ok := m.child.(*explorer); ok && e.keywords == nil && e.fixes == nil && !e.searching && !e.help && e.draft().opt == 0 {
			item := pendingItem{target: e.session.target, use: e.draft().use}
			m.stop()
			cmd := m.saveRequest(item, false)
			if m.page.request.name != "pending" {
				m.pendingToggle()
			}
			return cmd
		}
	}
	if key, ok := msg.(tea.KeyPressMsg); ok && (key.String() == "esc" || key.String() == "q" && len(m.queue.current()) > 0) {
		back := false
		switch c := m.child.(type) {
		case *explorer:
			back = c.keywords == nil && c.fixes == nil && !c.searching && !c.help
		case *mergeMonitor:
			back = c.find == nil && c.chart == nil && c.budget == nil && !c.help
		}
		if back {
			m.stop()
			if key.String() == "q" {
				return m.quitDashboard()
			}
			return nil
		}
	}
	_, cmd := m.child.Update(msg)
	switch c := m.child.(type) {
	case *explorer:
		m.terminalTheme = c.terminalTheme
	case *mergeMonitor:
		m.terminalTheme = c.terminalTheme
	}
	return m.wrap(cmd)
}

func (m *dashboard) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.update(msg)
	if cmd == nil && !m.loading && m.child == nil {
		cmd = m.previewSelection()
	}
	return m, tea.Batch(cmd, m.homeCheck())
}

func (m *dashboard) update(msg tea.Msg) tea.Cmd {
	switch v := msg.(type) {
	case healthReady:
		m.receiveHealth(v)
		return nil
	case pendingReady:
		q := &m.queue
		if v.serial == q.serial && q.cancel != nil {
			q.reviewNow = nil
			q.cancel()
			q.cancel = nil
			q.result = v.result
			if m.page.request.name == "pending" {
				m.page = m.pendingPage()
			}
		}
		return nil
	case pendingDone:
		return m.finishPending(v.err)
	case previewResult:
		m.receivePreview(v)
		return nil
	case deskLoaded:
		return m.accept(v)
	case deskChild:
		if v.id != m.id || m.child == nil {
			return nil
		}
		msg = v.msg
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
		if v.Width < 42 || v.Height < 13 {
			m.confirm = nil
		}
	}
	if m.child != nil {
		return m.childUpdate(msg)
	}
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		return m.key(v.String())
	case tea.MouseClickMsg:
		m.point(v.Mouse(), false)
	case tea.MouseWheelMsg:
		m.point(v.Mouse(), true)
	case tea.PasteMsg:
		if m.prompt != nil {
			appendQuery(&m.prompt.name, v.Content)
			m.prompt.cursor = 0
		} else if m.menu != nil {
			if !m.menu.themes && !m.menu.sorting {
				appendQuery(&m.menu.query, v.Content)
				m.menu.cursor = 0
			}
		} else if m.page.search {
			appendQuery(&m.page.filter, v.Content)
			m.page.refilter()
		}
	}
	return nil
}
func (m *dashboard) key(k string) tea.Cmd {
	p := &m.page
	if m.queue.applying {
		return nil
	}
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.prompt != nil {
		return m.draftKey(k)
	}
	if m.menu != nil {
		return m.menuKey(k)
	}
	if m.loading {
		if k == "q" {
			m.stop()
			return m.quitDashboard()
		}
		if k == "esc" {
			m.stop()
			if p.title == "" {
				return tea.Quit
			}
		}
		return nil
	}
	if m.confirm != nil {
		return m.confirmKey(k)
	}
	if p.search {
		p.searchKey(k)
		return nil
	}
	if k == "?" || (m.help && k == "esc") {
		m.help = !m.help
		return nil
	}
	if k == "q" {
		return m.quitDashboard()
	}
	if k == "t" {
		m.cycle()
		return nil
	}
	if m.help {
		return nil
	}
	if m.notice != "" && k == "esc" && !(p.request.name == "pending" && p.filter != "") {
		m.notice = ""
		if len(p.rows) == 0 && len(m.stack) == 0 {
			return m.quitDashboard()
		}
		return nil
	}
	m.notice = ""
	return m.navigate(navigationKey(k))
}
func (m *dashboard) confirmKey(k string) tea.Cmd {
	req := *m.confirm
	m.confirm = nil
	if k != "y" {
		return nil
	}
	switch req.name {
	case "bugs":
		return m.open(req)
	case "draft":
		return m.reopenDraft(req.arg)
	case "pending":
		return m.applyPending(req.arg)
	case "discard":
		return tea.Quit
	case "apply":
		p := &m.page
		if *pretend || p.draft == nil || !allowDashboardWrites() {
			m.notice = "Review only."
			return nil
		}
		if err := p.draft.selection.Apply(m.ctx, p.draft.keep); err != nil {
			m.notice = err.Error()
			return nil
		}
		if n := len(m.stack); n > 0 {
			m.page = m.stack[n-1]
			m.stack = m.stack[:n-1]
		}
		return m.open(screenRequest{name: "dispatch-conf"})

	case "ack":
		if err := acknowledge(m.ctx, req); err != nil {
			m.notice = err.Error()
			return nil
		}
		return m.open(m.page.request)
	}
	return nil
}

func (m *dashboard) navigate(k string) tea.Cmd {
	p := &m.page
	if p.retention != nil && (k == "space" || k == " " || k == "u") {
		if !p.toggleRetention(k == "u") {
			m.notice = "Only proposed removals can be pinned."
		}
		return nil
	}
	if p.fixes != nil && k == "enter" {
		return m.tryPendingFix()
	}
	if p.request.name == "compare" || p.request.name == "decision" || p.fixes != nil {
		switch k {
		case "P":
			p.focus = false
			p.filter = ""
			k = "esc"
		case "U", "Y", "ctrl+p", ":":
			return nil
		}
	}
	if p.request.name == "pending" {
		switch k {
		case "A", "x", "r", "f", "e", "n", "N", "w", "o", "d", "D":
			return m.pendingKey(k)
		case "esc", "backspace", "h":
			if !p.focus && p.filter == "" {
				return m.pendingKey("P")
			}
		case "/":
			if m.queue.cancel != nil {
				m.notice = "Wait for the review before searching."
				return nil
			}
		case "ctrl+p", ":":
			return nil
		}
	}
	return m.navigatePage(k)
}

func (m *dashboard) navigatePage(k string) tea.Cmd {
	p := &m.page
	switch k {
	case "P", "U", "Y":
		return m.pendingKey(k)
	case "+", "-":
		return m.stagePackage(k)
	case "ctrl+p", ":":
		m.menu = &deskMenu{}
	case "T":
		m.menu = &deskMenu{themes: true, original: m.terminalTheme, cursor: int(m.terminalTheme)}
	case "s":
		if p.sortable() {
			m.menu = &deskMenu{sorting: true}
			for i, o := range p.orders() {
				if o.key == p.order.key {
					m.menu.cursor = i
				}
			}
		}
	case "S":
		if p.order.key != "" {
			return m.sortPage(deskOrder{p.order.key, !p.order.desc})
		}
	case "M":
		m.mouse = !m.mouse
	case "esc", "backspace":
		if p.focus {
			p.focus = false
			return nil
		}
		if p.filter != "" {
			p.filter = ""
			p.refilter()
			return nil
		}
		if n := len(m.stack); n > 0 {
			m.page = m.stack[n-1]
			m.stack[n-1] = deskPage{}
			m.stack = m.stack[:n-1]
			return nil
		}
		return m.quitDashboard()
	case "/":
		p.search = true
		p.original = p.filter
		p.before = p.cursor
		p.focus = false
	case "i":
		if p.scopeLabel() != "" {
			p.focus = false
			p.localOnly = !p.localOnly
			p.refilterKeeping(p.current())
		}
	case "f":
		if p.request.name == "overlays" {
			return m.load(p.request, true)
		}
	case "A":
		if p.openBugs() {
			return m.open(screenRequest{name: "bugs", arg: "--all\x00" + p.request.arg, flag: "all"})
		}
		return m.activate(k)
	case "r":
		return m.open(p.request)
	case "n", "N":
		if p.showingDiff() {
			p.jumpDiff(k == "N")
		}
	case "tab":
		p.focus = !p.focus
	case "h":
		if !p.focus && len(m.stack) == 0 && p.filter == "" {
			return nil
		}
		return m.key("esc")
	case "l":
		if r := p.current(); r != nil && r.next.name != "" {
			return m.activate("enter")
		}
		p.focus = true
	case "right":
		if p.focus {
			return m.activate("enter")
		}
		p.focus = true
	case "left":
		if p.focus {
			p.focus = false
		} else {
			return m.key("esc")
		}
	case "down", "up", "pgup", "pgdown", "home", "end", "ctrl+u", "ctrl+d":
		p.move(k, m.pageRows())
	default:
		return m.activate(k)
	}
	return nil
}
func (m *dashboard) activate(k string) tea.Cmd {
	p := &m.page
	r := p.current()
	if r == nil {
		return nil
	}
	if p.draft != nil {
		if k == "space" || k == " " {
			p.toggleOption()
			return nil
		}
		if k == "u" {
			switch {
			case len(p.draft.keep) == 0:
				m.notice = "Select additions with Space first."
			case !p.focus || p.visible[p.cursor] != p.draft.proposed:
				p.filter = ""
				p.refilter()
				p.cursor = p.draft.proposed
				p.focus = true
			case !allowDashboardWrites():
				m.notice = "Review only. No files changed."
			default:
				m.confirm = &screenRequest{name: "apply"}
			}
			return nil
		}
	}
	if k == "enter" {
		if r.next.name != "" {
			if p.request.name == "why" && r.next.name == "why" {
				for i := len(m.stack) - 1; i >= 0; i-- {
					if m.stack[i].request == r.next {
						m.page = m.stack[i]
						m.stack = m.stack[:i]
						m.notice = "Back at " + r.next.arg + " · already on this path."
						return nil
					}
				}
			}
			if saved := p.cached(r.next); saved != nil && len(saved.rows) > 0 {
				m.stack = append(m.stack, *p)
				m.page = *saved
				return nil
			}
			return m.open(r.next)
		}
		p.focus = !p.focus
		return nil
	}
	for _, a := range r.extra {
		if a.key != k {
			continue
		}
		if a.target.name == "bugs" {
			m.confirm = &a.target
			return nil
		}
		if a.target.name == "ack" {
			if *pretend {
				m.notice = "Pretend mode leaves news unread."
				return nil
			}
			m.confirm = &a.target
			return nil
		}
		return m.open(a.target)
	}
	return nil
}
func (p *deskPage) searchKey(k string) {
	switch k {
	case "esc":
		p.filter = p.original
		p.refilter()
		p.cursor = p.before
		p.search = false
	case "enter":
		if len(p.visible) > 0 || p.filter == "" {
			p.search = false
		}
	case "down", "up":
		p.move(k, 0)
	default:
		if editQuery(&p.filter, k) {
			p.refilter()
		}
	}
}
func (p *deskPage) move(k string, page int) {
	if p.focus {
		p.scroll = movePosition(p.scroll, p.limit, page, k)
		return
	}
	p.reset()
	p.cursor = movePosition(p.cursor, len(p.visible)-1, page, k)
}
