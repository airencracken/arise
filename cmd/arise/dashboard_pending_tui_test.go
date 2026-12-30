//go:build tui

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/charmbracelet/x/ansi"
)

func TestPendingEditsAndLateResults(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 85, height: 20}
	defer m.queue.invalidate()
	m.page.request = screenRequest{name: "search", flag: "testing"}
	m.page.add("cat/a", "", "").local = true
	m.page.add("cat/b", "", "")
	m.page.refilter()
	m.key("+")
	first := m.queue.serial
	m.key("-")
	m.update(pendingReady{first, &pendingReview{digest: "stale"}})
	if m.queue.result != nil {
		t.Fatal("used superseded approval")
	}
	if item := m.queue.current()["cat/a"]; !item.remove || item.target != "cat/a::testing" {
		t.Fatal(item)
	}
	m.key("j")
	m.key("-")
	if !strings.Contains(m.notice, "not installed") || len(m.queue.current()) != 1 {
		t.Fatal(m.notice)
	}
	m.key("P")
	m.key("U")
	if m.queue.current()["cat/a"].remove {
		t.Fatal("undo did not restore install")
	}
	m.key("Y")
	if !m.queue.current()["cat/a"].remove {
		t.Fatal("redo did not restore removal")
	}
	m.key("x")
	if len(m.queue.current()) != 0 || m.queue.cancel != nil {
		t.Fatal("last request not cleared")
	}
	m.key("U")
	m.key("P")
	if m.page.current().name != "cat/b" {
		t.Fatal("lost browser position")
	}
	m.key("+")
	m.key("Y")
	if len(m.queue.current()) != 2 {
		t.Fatal("redo crossed a new edit")
	}
	m.key("q")
	if m.confirm == nil || m.key("n") != nil || len(m.queue.current()) != 2 {
		t.Fatal("discard cancellation")
	}
	m.key("P")
	m.update(pendingReady{m.queue.serial, &pendingReview{problem: "missing cat/c"}})
	for _, w := range []int{42, 80, 130} {
		m.width = w
		if got := ansi.Strip(m.render()); !strings.Contains(got, "missing cat/c") || !strings.Contains(got, "U undo") {
			t.Fatal(got)
		}
	}
	if m.key("A") != nil || m.confirm != nil {
		t.Fatal("approved blocked request")
	}
}

func TestPendingStages(t *testing.T) {
	m := &dashboard{ctx: t.Context(), page: deskPage{request: screenRequest{name: "pending"}}}
	defer m.queue.invalidate()
	key := useEdit{"cat/tool:0", "extra"}
	use := useDraft{key: true}
	m.stage(pendingItem{target: "cat/tool", use: use})
	use[key] = false
	m.stage(pendingItem{target: "cat/old", remove: true})
	for _, stage := range []string{useStage, "install", "uninstall"} {
		r := &pendingReview{}
		if err := r.collect(m.queue.current()); err != nil || r.stage != stage {
			t.Fatalf("%s: %v %s", stage, err, r.stage)
		}
		if stage == useStage && !r.use[key] {
			t.Fatal("draft mutated after staging")
		}
		if stage != "uninstall" && (len(r.later) != 1 || r.later[0] != "cat/old") {
			t.Fatal("lost deferred removal")
		}
		m.queue.result = r
		m.finishPending(nil)
		m.key("U")
		if m.queue.result != nil || m.queue.cursor != 0 {
			t.Fatal("reused previous stage")
		}
	}
	if len(m.queue.current()) != 0 {
		t.Fatal("requests left after apply")
	}
	m.stage(pendingItem{target: "--help"})
	if len(m.queue.current()) != 0 {
		t.Fatal("accepted option as package")
	}
	m.stage(pendingItem{target: "cat/tool"})
	m.queue.result = &pendingReview{stage: "install", digest: "old"}
	m.finishPending(errors.New("state changed"))
	if m.queue.result.digest != "" || len(m.queue.current()) != 1 || !strings.Contains(m.page.current().text, "state changed") {
		t.Fatal("failed stage did not invalidate review and retain queue")
	}
}

func TestPendingInterruptedInstall(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 42, height: 16}
	m.queue.replace("cat/tool", pendingItem{target: "cat/tool"})
	m.queue.replace("cat/old", pendingItem{target: "=cat/old-1", remove: true})
	m.queue.result = &pendingReview{stage: "install", digest: "old"}
	m.queue.applying = true
	err := exec.Command("sh", "-c", "exit 130").Run()
	if m.finishPending(err) != nil || m.queue.applying || m.queue.result.digest != "" || len(m.queue.current()) != 2 {
		t.Fatal("interruption must block the queue and invalidate approval")
	}
	if got := ansi.Strip(m.render()); !strings.Contains(got, "Install interrupted") {
		t.Fatal(got)
	}
	for _, hint := range []string{"arise recover status", "--resume-file", "--pretend --resume", "new plan"} {
		if !strings.Contains(m.page.current().text, hint) {
			t.Fatalf("missing %q in %s", hint, m.page.current().text)
		}
	}
	if m.key("A") != nil || m.confirm != nil {
		t.Fatal("interrupted plan still actionable")
	}
}

func TestPendingReviewIntegrity(t *testing.T) {
	valid := jsonPlan{Schema: 1, Operation: "install", Complete: true, Targets: []string{"cat/a"}, PlanSHA256: strings.Repeat("a", 64), Resolution: jsonResolution{Verified: true, Verification: resolve.VerificationVerified}}
	r := pendingReview{stage: "install", targets: valid.Targets, plan: valid}
	if err := r.verify(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*jsonPlan){
		func(p *jsonPlan) { p.Operation = "uninstall" },
		func(p *jsonPlan) { p.Targets = []string{"cat/b"} },
		func(p *jsonPlan) { p.Complete = false },
		func(p *jsonPlan) { p.Resolution.Verified = false },
		func(p *jsonPlan) { p.PlanSHA256 = "invalid" },
		func(p *jsonPlan) { p.Conflicts = []string{"cycle"} },
	} {
		r.plan = valid
		change(&r.plan)
		if r.verify() == nil || r.digest != "" {
			t.Fatal("accepted invalid review")
		}
	}
	for _, key := range []useEdit{{"cat/a:0", "extra"}, {"cat/a:0\ncat/b:0", "bad"}, {"cat/a:0", "foo\ncat/b bar"}} {
		set := pendingSet{"a": {target: "cat/a", use: useDraft{key: true}}, "b": {target: "cat/b", use: useDraft{key: false}}}
		if new(pendingReview).collect(set) == nil {
			t.Fatalf("accepted conflicting or invalid change %q", key)
		}
	}
}

func TestPendingUSEFragment(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "zzzz-arise-1")
	if err := publishUseFragment(dest, "cat/a:0 test\n"); err != nil {
		t.Fatal(err)
	}
	if publishUseFragment(dest, "replacement") == nil || publishUseFragment(filepath.Join(dir, "earlier"), "foo") == nil {
		t.Fatal("allowed clobber or wrong order")
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "cat/a:0 test\n" {
		t.Fatal(string(b), err)
	}
	link := filepath.Join(t.TempDir(), "package.use")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if publishUseFragment(filepath.Join(link, "zzzz-arise-2"), "x") == nil {
		t.Fatal("followed directory symlink")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatal("temporary files left behind", err)
	}
}

func TestPendingSearchAndWarnings(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 85, height: 20}
	m.queue.replace("cat/tool", pendingItem{target: "cat/tool"})
	m.queue.result = &pendingReview{stage: "install", warnings: []string{"needs attention"}, plan: jsonPlan{
		Actions:   []jsonAction{{CPV: "cat/tool-1", Action: "install", Reason: "selected build"}},
		Uninstall: []jsonAction{{CPV: "cat/old-1", Action: "uninstall"}},
	}}
	m.page = m.pendingPage()
	m.key("n")
	if m.page.current().tag != "warning" {
		t.Fatal(m.page.current())
	}
	m.key("n")
	if m.page.current().name != "cat/old-1" {
		t.Fatal(m.page.current())
	}
	m.key("N")
	if m.page.current().tag != "warning" {
		t.Fatal(m.page.current())
	}
	m.key("/")
	for _, r := range "selected build" {
		m.key(string(r))
	}
	m.key("enter")
	if len(m.page.visible) != 1 || m.page.current().name != "cat/tool-1" {
		t.Fatal(m.render())
	}
	m.key("A")
	if m.confirm != nil || !strings.Contains(m.notice, "Clear the search") {
		t.Fatal("approval offered for filtered actions", m.notice)
	}
	m.key("esc")
	if m.page.request.name != "pending" || len(m.page.visible) != 5 || m.page.filter != "" {
		t.Fatal(m.render())
	}
}

func TestPendingSaveDraftIsIdempotent(t *testing.T) {
	m := &dashboard{ctx: t.Context()}
	defer m.queue.invalidate()
	key := useEdit{"cat/player:0", "codec"}
	item := pendingItem{target: "=cat/player-1::test", use: useDraft{key: true}}
	m.stage(item)
	serial := m.queue.serial
	m.saveRequest(item, false)
	if m.queue.serial != serial || !m.queue.draft(screenRequest{name: "explore", arg: item.target})[key] {
		t.Fatal("reopening removed the draft")
	}
	if m.queue.draft(screenRequest{name: "explore", arg: "cat/player"}) != nil {
		t.Fatal("unexpected draft on another target")
	}
	groups := testExplorer(t).groups
	if err := validateDraft(groups, item.use); err != nil {
		t.Fatal(err)
	}
	if validateDraft(nil, item.use) == nil || validateDraft([][]useChoice{{{key: key, lock: "masked"}}}, item.use) == nil {
		t.Fatal("silently reused unavailable edit")
	}
	m.saveRequest(pendingItem{target: item.target}, false)
	m.key("U")
	if !m.queue.current()["cat/player"].use[key] {
		t.Fatal("undo lost staged edit")
	}
}

func TestPendingBoundedRemoval(t *testing.T) {
	r := &pendingReview{targets: []string{"=cat/a-1::gentoo", "=cat/b-1::local"}}
	r.plan.Uninstall = []jsonAction{{CPV: "cat/b-1", Repository: "local"}, {CPV: "cat/a-1", Repository: "gentoo"}}
	if !r.matchesRemovals() {
		t.Fatal("dependency order should not affect the selection")
	}
	for _, a := range []jsonAction{{CPV: "cat/a-1", Repository: "local"}, {CPV: "cat/a-2", Repository: "gentoo"}, {CPV: "cat/b-1", Repository: "local"}} {
		r.plan.Uninstall[1] = a
		if r.matchesRemovals() {
			t.Fatal("unexpected version, repository, or duplicate", a)
		}
	}
}

func TestPendingBuildCosts(t *testing.T) {
	r := pendingReview{stage: "install"}
	for i, seconds := range []int{10, 0, 3700, 70, 50} {
		r.plan.Actions = append(r.plan.Actions, jsonAction{CPV: []string{"cat/first-1", "cat/unknown-1", "cat/slow-1", "cat/mid-1", "cat/last-1"}[i], Action: "install"})
		r.cost.costs = append(r.cost.costs, buildCost{elapsed: time.Duration(seconds) * time.Second, timed: seconds > 0})
	}
	lines := r.longestBuilds()
	if len(lines) != 4 || !strings.Contains(lines[1], "cat/slow-1") || !strings.Contains(lines[2], "cat/mid-1") || !strings.Contains(lines[3], "cat/last-1") {
		t.Fatal(lines)
	}
	m := dashboard{}
	m.queue.replace("cat/first", pendingItem{target: "cat/first"})
	m.queue.result = &r
	page := m.pendingPage()
	if page.rows[2].name != "cat/first-1" || !strings.Contains(page.rows[3].text, "Merge estimate   unknown") || !strings.Contains(page.rows[4].text, "1h 01m") {
		t.Fatal("changed order or misreported missing time", page.rows)
	}
}

// Exercise the real preview scheduling with a draft rejected before any I/O.
// The virtual clock distinguishes deliberate batching from process latency.
func TestPendingExplicitReviewSkipsEditDelay(t *testing.T) {
	for _, action := range []string{"edit", "P", "r"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &dashboard{ctx: t.Context()}
				defer m.queue.invalidate()
				m.page.request.name = "search"
				cmd := m.stage(pendingItem{target: "cat/tool", use: useDraft{{atom: "invalid", flag: "extra"}: true}})
				start := time.Now()
				ready := make(chan tea.Msg, 1)
				go func() { ready <- cmd() }()
				synctest.Wait()
				select {
				case <-ready:
					t.Fatal("a rapid edit started a preview immediately")
				default:
				}
				if action != "edit" {
					m.key("P")
				}
				if action == "r" {
					refresh := m.key("r")
					m.update(refresh())
					m.update(<-ready)
				} else {
					m.update(<-ready)
				}
				if m.queue.result == nil || !strings.Contains(m.queue.result.problem, "invalid USE edit") {
					t.Fatal("missing preview result")
				}
				if elapsed := time.Since(start); (elapsed == 0) != (action != "edit") {
					t.Fatalf("unexpected delay for %s: %v", action, elapsed)
				}
			})
		})
	}
}

func TestPendingLateResultCannotReplaceReviewedPlan(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 120, height: 30}
	defer m.queue.invalidate()
	m.stage(pendingItem{target: "cat/first"})
	m.key("P")
	old := pendingReady{m.queue.serial, &pendingReview{stage: "install", digest: "obsolete"}}
	m.key("r")
	fresh := &pendingReview{stage: "install", digest: "reviewed"}
	m.update(pendingReady{m.queue.serial, fresh})
	m.update(old)
	if m.queue.result != fresh || !strings.Contains(m.page.current().text, "reviewed") {
		t.Fatal("a late result replaced the plan or its displayed digest")
	}
}
