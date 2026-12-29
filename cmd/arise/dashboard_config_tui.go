//go:build tui

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/dispatchconf"
	"github.com/airencracken/arise/internal/portage"
)

type deskDraft struct {
	selection *dispatchconf.Selection
	keep      map[int]bool
	proposed  int
}

func deskConfig(ctx context.Context, current string) (deskPage, error) {
	p := deskPage{title: "CONFIGURATION", summary: "Protected updates   Enter compares local and incoming settings"}
	opts := dispatchconf.DefaultOptions()
	opts.Root = commandEnv("EROOT", commandEnv("ROOT", "/"))
	opts.HookDir = filepath.Join(opts.Root, "etc/portage/conf-update.d")
	cfg, err := portage.LoadEffectiveConfigWithEnvironment(*portageConfigRoot, os.Environ())
	if err != nil {
		return p, err
	}
	opts.Protect = strings.Fields(cfg.MakeConf["CONFIG_PROTECT"])
	opts.Mask = strings.Fields(cfg.MakeConf["CONFIG_PROTECT_MASK"])
	if len(opts.Protect) == 0 {
		return p, fmt.Errorf("empty CONFIG_PROTECT")
	}
	opts, err = dispatchconf.LoadConfig(filepath.Join(opts.Root, "etc/dispatch-conf.conf"), "", opts)
	if err != nil {
		return p, err
	}
	opts.ArchiveDir = filepath.Join(opts.Root, opts.ArchiveDir)
	list, err := dispatchconf.Discover(opts)
	if err != nil {
		return p, err
	}
	var archives map[int]sortValue
	if current == "" {
		archives = p.sortColumn("Backups", true)
	}
	for _, c := range list {
		if c.Masked {
			continue
		}
		if current != "" && current != c.Current {
			continue
		}
		if err := ctx.Err(); err != nil {
			return p, err
		}
		rel, err := filepath.Rel(opts.Root, c.Current)
		if err != nil {
			return p, err
		}
		if current != "" {
			s, err := dispatchconf.ReviewOptions(opts, c)
			if s == nil {
				return p, err
			}
			return selectionPage(s, c.Current, err), nil
		}
		text := "# Local\n" + c.Current + "\n\n# Incoming\n" + c.New + "\n\n# Archived versions\n"
		versions, err := dispatchconf.Versions(opts, "/"+rel)
		if err != nil {
			text += "! " + err.Error()
		}
		for _, v := range versions {
			text += v.Modified.Local().Format("2006-01-02 15:04") + "   " + v.Path + "\n"
		}
		archives[len(p.rows)] = sortCount(len(versions))
		p.add("/"+rel, "pending", text, screenRequest{name: "dispatch-conf", arg: c.Current})
	}
	if current != "" {
		return p, fmt.Errorf("update is no longer pending")
	}
	return p, nil
}
func selectionPage(s *dispatchconf.Selection, path string, parseErr error) deskPage {
	p := deskPage{title: "COMPARE", summary: path}
	local, incoming := s.Text()
	if strings.Count(local, "\n")+strings.Count(incoming, "\n") < 20000 {
		p.add("Changes", "compare", "").diff = configDiff(local, incoming)
	}
	p.add("Local file", "local", local)
	p.add("Incoming file", "new", incoming)
	if parseErr != nil {
		p.add("Manual review", "required", parseErr.Error()+"\nUse arise dispatch-conf for a visual merge.")
		return p
	}
	if len(s.Options()) == 0 {
		p.summary = "No new simple options. Review the two files."
		return p
	}
	p.draft = &deskDraft{selection: s, keep: map[int]bool{}, proposed: len(p.rows)}
	p.add("Proposed file", "draft", local)
	for _, option := range s.Options() {
		p.add(option, "skip", "New option\n"+option)
	}
	return p
}
func (p *deskPage) toggleOption() {
	row := p.current()
	if row == nil {
		return
	}
	idx := p.visible[p.cursor] - p.draft.proposed - 1
	if idx < 0 {
		return
	}
	d := p.draft
	if d.keep[idx] {
		delete(d.keep, idx)
		row.tag = "skip"
	} else {
		d.keep[idx] = true
		row.tag = "add"
	}
	p.rows[d.proposed].text = d.selection.Preview(d.keep)
	p.summary = p.request.arg + "   " + reportCount(len(d.keep), "addition") + "   Local settings preserved"
	p.reset()
}

func allowDashboardWrites() bool {
	return !*pretend && commandEnv("ROOT", "/") == "/" && commandEnv("EROOT", "/") == "/" && targetPrefix() == "" && filepath.Clean(*portageConfigRoot) == "/etc/portage"
}
