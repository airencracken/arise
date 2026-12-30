//go:build tui

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
