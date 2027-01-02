//go:build tui

package main

import "testing"

func TestReadinessRoutes(t *testing.T) {
	t.Setenv("ROOT", t.TempDir())
	t.Setenv("EPREFIX", "")
	menu := deskRescue()
	for _, name := range []string{"network", "graphics", "session", "bootstrap-plan"} {
		cmd, args := "doctor", []string{name, "--tui"}
		if name == "bootstrap-plan" {
			cmd, args = "rescue", []string{name, "@world", "--tui"}
		}
		req, err := dashboardRequest(cmd, args)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, row := range menu.rows {
			if row.next == req {
				found = true
			}
		}
		if !found {
			t.Fatal(req)
		}
		if cmd == "doctor" {
			if page, err := loadDesk(t.Context(), req); err != nil || len(page.rows) < 2 {
				t.Fatal(page, err)
			}
		}
	}
}
