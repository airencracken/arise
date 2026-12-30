//go:build tui

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/news"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

func deskNews(ctx context.Context) (deskPage, error) {
	p := deskPage{title: "NEWS"}
	paths, err := newsPaths()
	if err != nil {
		return p, err
	}
	n := gentooling.NewsContext{}
	cfg, cfgErr := portage.LoadEffectiveConfig(*portageConfigRoot)
	pkgs, issues, vdbErr := vdb.ScanWithIssues(ctx, *vdbDir, false)
	known := cfgErr == nil && vdbErr == nil && len(issues) == 0
	if known {
		n = newsContext(cfg, pkgs)
	}
	state, err := gentooling.ReadNewsState(ctx, paths, n)
	if err != nil {
		return p, err
	}
	unread, err := news.UnreadIDs(state)
	if err != nil {
		return p, err
	}
	applicable := map[string]bool{}
	for _, i := range state.Relevant {
		applicable[i.ID] = true
	}
	slices.Reverse(state.Items)
	slices.SortStableFunc(state.Items, func(a, b gentooling.NewsItem) int {
		if unread[a.ID] == unread[b.ID] {
			return 0
		}
		if unread[a.ID] {
			return -1
		}
		return 1
	})
	p.localOnly, p.newsUnknown = known, !known
	dates := p.sortColumn("Date", true)
	for _, i := range state.Items {
		tag := "read"
		if unread[i.ID] {
			tag = "unread"
		}
		status := "Applies to this system"
		if !known {
			status = "Applicability unknown. Check profile and VDB."
		} else if !applicable[i.ID] {
			tag = "archive"
			if unread[i.ID] {
				tag = "archive unread"
			}
			status = "Outside the current profile or installed package selection"
		}
		text := fmt.Sprintf("%s\n%s   %s   revision %d\n%s\n%s\n\n%s", i.Title, i.Date, i.Author, i.Revision, status, i.ID, i.Body)
		if i.Date != "" {
			dates[len(p.rows)] = sortValue{label: i.Date}
		}
		r := p.add(i.Title, tag, text)
		r.local = applicable[i.ID]
		r.id = i.ID
		if known && applicable[i.ID] {
			r.action("p", "impact", screenRequest{name: "news-plan", arg: i.ID, flag: newsIdentity(i)})
		}
		// The legacy marker writer explicitly targets the Gentoo repository.
		if known && unread[i.ID] && paths.RepositoryName == "gentoo" && allowDashboardWrites() {
			r.action("a", "mark read", screenRequest{name: "ack", arg: i.ID, flag: newsIdentity(i)})
		}
	}
	p.summary = fmt.Sprintf("%s   %d current   %d archived   %d unread overall", paths.RepositoryName, len(applicable), len(p.rows)-len(applicable), len(unread))
	if !known {
		p.summary = "Applicability unknown. Check profile and VDB. Browsing only."
	}
	return p, nil
}
func newsIdentity(i gentooling.NewsItem) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%#v", i))))
}
func checkArticle(ctx context.Context, req screenRequest) (news.NewsItem, error) {
	paths, err := newsPaths()
	if err != nil {
		return news.NewsItem{}, err
	}
	state, err := gentooling.ReadNewsState(ctx, paths, gentooling.NewsContext{})
	if err != nil {
		return news.NewsItem{}, err
	}
	for _, item := range state.Items {
		if item.ID == req.arg && newsIdentity(item) == req.flag {
			return news.NewsItem{Path: filepath.Dir(item.Path), Title: item.Title}, nil
		}
	}
	return news.NewsItem{}, fmt.Errorf("article changed or disappeared. Refresh before continuing")
}
func acknowledge(ctx context.Context, req screenRequest) error {
	paths, err := newsPaths()
	if err != nil {
		return err
	}
	if !allowDashboardWrites() || paths.RepositoryName != "gentoo" {
		return fmt.Errorf("read markers are disabled here")
	}
	item, err := checkArticle(ctx, req)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return news.MarkRead(paths.StateDirectory, item)
}

func deskImpact(ctx context.Context, req screenRequest) (deskPage, error) {
	p := deskPage{title: "NEWS  /  IMPACT"}
	plan, err := buildNewsPlan(ctx, "", req.arg)
	if err != nil {
		return p, err
	}
	if _, err = checkArticle(ctx, req); err != nil {
		return p, err
	}
	p.summary = fmt.Sprintf("%d independent package checks   %d blocked   No commands executed", plan.Checks, plan.Blocked)
	for _, i := range plan.Items {
		for _, s := range i.Steps {
			text := fmt.Sprintf("# %s\nLines %d–%d\n%s\n", i.Title, s.First, s.Last, s.Text)
			label, tag := fmt.Sprintf("Review line %d", s.First), "manual"
			if s.Kind != "review" {
				label = previewCommand(s)
				tag = "preview"
				text += "\n# Independent preview\n" + label + "\n" + strings.Join(s.Actions, "\n")
			}
			if s.Issue != "" {
				tag = "blocked"
				text += "\n! " + s.Issue
			}
			p.add(label, tag, text)
		}
	}
	if len(p.rows) == 0 {
		p.summary = "No recognized migration steps. Review the article manually."
	}
	return p, nil
}
