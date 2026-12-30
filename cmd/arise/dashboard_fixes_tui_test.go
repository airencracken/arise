//go:build tui

package main

import (
	"reflect"
	"testing"
)

func TestPendingFixesReviewAndUndo(t *testing.T) {
	s, set := blockedPair(t)
	var review pendingReview
	if err := review.collect(set); err != nil {
		t.Fatal(err)
	}
	report, err := review.searchFixes(t.Context(), s, set)
	if err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), width: 42, height: 13}
	defer m.queue.invalidate()
	m.queue.record(set)
	before := set.document()
	m.stack = []deskPage{{request: screenRequest{name: "pending"}}}
	m.page = pendingFixPage(report, m.queue.serial)
	m.page.request = screenRequest{name: "pending-fixes"}
	m.page.refilter()
	m.key("G")
	if m.key("enter") != nil || !reflect.DeepEqual(m.queue.current().document(), before) {
		t.Fatal("accepted blocked trial")
	}
	m.key("g")
	m.queue.invalidate()
	if m.key("enter") != nil {
		t.Fatal("accepted stale trial")
	}
	m.page.fixes.serial = m.queue.serial
	if m.key("enter") == nil || m.queue.result != nil || m.page.request.name != "pending" || !reflect.DeepEqual(m.queue.current().document(), report.Fixes[0].Draft) {
		t.Fatal("expected a fresh combined review")
	}
	if m.key("A") != nil || m.confirm != nil {
		t.Fatal("approved a trial")
	}
	m.key("U")
	if !reflect.DeepEqual(m.queue.current().document(), before) {
		t.Fatal("undo did not restore both requests")
	}
}

func TestPendingSearchNeedsConflict(t *testing.T) {
	r := &pendingReview{stage: "install", targets: []string{"cat/client"}, problem: "cannot read world"}
	if r.canSearch() {
		t.Fatal("offered USE edits for a failed system check")
	}
	r.problem = r.previewError([]byte(`{"conflicts":["missing dependency flag"]}`), "", nil).Error()
	if !r.canSearch() {
		t.Fatal("missing conflict search")
	}
	r.interrupted = true
	if r.canSearch() {
		t.Fatal("offered USE edits during recovery")
	}
}
