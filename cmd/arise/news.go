package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/news"
)

func runNews(args []string) {
	newsDir := filepath.Join(*repoPath, "metadata", "news")
	markerDir := commandRootPath("/var/lib/gentoo/news")
	subCmd := "list"
	if len(args) > 0 {
		subCmd = args[0]
		args = args[1:]
	}

	switch subCmd {
	case "plan":
		if code := runNewsPlan(commandContext, args, os.Stdout, os.Stderr, time.Now()); code != 0 {
			os.Exit(code)
		}
	case "list":
		items, err := news.ReadNews(newsDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "news: %v\n", err)
			os.Exit(1)
		}

		if len(items) == 0 && !*jsonOutput {
			fmt.Println("No news items found.")
			return
		}

		unread, err := news.ReadUnreadNews(newsDir, markerDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "news: unread state: %v\n", err)
			os.Exit(1)
		}
		if *jsonOutput {
			markers := unreadNewsPaths(unread)
			var rows []resultFields
			for i, item := range items {
				rows = append(rows, resultFields{"number": i + 1, "path": item.Path, "title": item.Title, "date": item.Date, "revision": item.Revision, "unread": markers[item.Path]})
			}
			mustEmitResults("news", "list", rows)
			return
		}
		writeNewsList(os.Stdout, items, unread)
	case "read":
		if len(args) != 1 {
			fmt.Fprintf(os.Stderr, "news read: missing news item specifier\n")
			os.Exit(1)
		}

		items, err := news.ReadNews(newsDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "news: list: %v\n", err)
			os.Exit(1)
		}

		// "all" marks everything as read
		if args[0] == "all" {
			if *pretend {
				if *jsonOutput {
					mustEmitResults("news", "read", []resultFields{{"all": true, "count": len(items), "preview": true}})
					return
				}
				fmt.Printf("Would mark %d news items as read.\n", len(items))
				return
			}
			for _, item := range items {
				if err := news.MarkRead(markerDir, item); err != nil {
					fmt.Fprintf(os.Stderr, "news: mark read: %v\n", err)
					os.Exit(1)
				}
			}
			fmt.Printf("Marked %d news items as read.\n", len(items))
			return
		}

		item, err := selectNewsItem(items, args[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "news read: %v\n", err)
			os.Exit(1)
		}
		if *pretend {
			if *jsonOutput {
				mustEmitResults("news", "read", []resultFields{{"path": item.Path, "preview": true}})
				return
			}
			fmt.Printf("Would mark news item %s as read.\n", args[0])
			return
		}
		if err := news.MarkRead(markerDir, item); err != nil {
			fmt.Fprintf(os.Stderr, "news: mark read: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Marked news item %s as read.\n", color.Bold(args[0]))
	case "display":
		if len(args) != 1 {
			fmt.Fprintf(os.Stderr, "news display: missing news item number or specifier\n")
			os.Exit(1)
		}

		allItems, err := news.ReadNews(newsDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "news: %v\n", err)
			os.Exit(1)
		}
		item, err := selectNewsItem(allItems, args[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "news display: %v\n", err)
			os.Exit(1)
		}
		if *jsonOutput {
			mustEmitResults("news", "display", []resultFields{{"path": item.Path, "title": item.Title, "date": item.Date, "revision": item.Revision, "author": item.Author, "format": item.NewsItemFormat, "body": item.Body}})
			return
		}
		fmt.Printf("\n  %s %s\n", color.BoldCyan("Title:"), color.Bold(item.Title))
		fmt.Printf("  %s %s\n", color.Bold("Author:"), item.Author)
		fmt.Printf("  %s %s\n", color.Bold("Date:"), item.Date)
		fmt.Printf("  %s %s\n", color.Bold("Format:"), item.NewsItemFormat)
		fmt.Printf("\n%s\n", item.Body)
		if *pretend {
			return
		}
		if err := news.MarkRead(markerDir, item); err != nil {
			fmt.Fprintf(os.Stderr, "news: mark read: %v\n", err)
		}
	default:
		fmt.Fprintf(os.Stderr, "news: unknown subcommand %q\n", subCmd)
		fmt.Fprintf(os.Stderr, "Usage: arise news [list|read|display|plan]\n")
		os.Exit(1)
	}
}

func unreadNewsPaths(unread []news.NewsItem) map[string]bool {
	unreadPaths := make(map[string]bool, len(unread))
	for _, item := range unread {
		unreadPaths[item.Path] = true
	}
	return unreadPaths
}

func writeNewsList(writer io.Writer, items, unread []news.NewsItem) {
	unreadPaths := unreadNewsPaths(unread)
	for index, item := range items {
		number := color.Cyan(fmt.Sprintf("%3d", index+1))
		status := "[ ]"
		if unreadPaths[item.Path] {
			status = color.BoldYellow("[N]")
		}
		fmt.Fprintf(writer, "%s %s %s: %s (rev %d)\n",
			number, status, color.Cyan(item.Date), color.Bold(item.Title), item.Revision)
	}
}

func selectNewsItem(items []news.NewsItem, specifier string) (news.NewsItem, error) {
	if number, err := strconv.Atoi(specifier); err == nil {
		if number < 1 || number > len(items) {
			return news.NewsItem{}, fmt.Errorf("item number %d is outside 1..%d", number, len(items))
		}
		return items[number-1], nil
	}
	for _, item := range items {
		if item.Path == specifier || filepath.Base(item.Path) == specifier {
			return item, nil
		}
	}
	return news.NewsItem{}, fmt.Errorf("unknown news item %q", specifier)
}
