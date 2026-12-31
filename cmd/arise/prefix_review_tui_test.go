//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPrefixReviewIsolatedAndReadOnly(t *testing.T) {
	m := prefixViewer{body: "/mnt/opt/gentoo\n" + strings.Repeat("files\n", 30) + "Confirm digest in CLI", width: 64, height: 10}
	if v := m.View(); !strings.Contains(v.Content, "/mnt/opt/gentoo") || strings.Contains(v.Content, "Confirm digest") {
		t.Fatal(v.Content)
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil {
		t.Fatal("Enter must never apply a repair")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if v := m.View(); !strings.Contains(v.Content, "Confirm digest in CLI") {
		t.Fatal(v.Content)
	}
}
