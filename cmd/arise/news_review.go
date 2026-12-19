package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/airencracken/arise/internal/durablefile"
	"github.com/airencracken/arise/internal/news"
)

func previewCommand(s news.Step) string {
	args := append([]string{"arise", "--pretend"}, s.Flags...)
	args = append(args, s.Kind)
	for _, target := range s.Targets {
		args = append(args, "'"+strings.ReplaceAll(target, "'", "'\\''")+"'")
	}
	return strings.Join(args, " ")
}

func (p newsPlan) print(w io.Writer, only int) error {
	if only == 0 {
		fmt.Fprintf(w, "News review  |  %s  |  %s  |  %d blocked\n", reportCount(len(p.Items), "item"), reportCount(p.Checks, "package check"), p.Blocked)
		if len(p.Items) == 0 {
			fmt.Fprintln(w, "No matching news. Include read items with arise news plan --since 1y.")
			return nil
		}
		fmt.Fprintln(w, "Each preview uses the current system independently. Read the conditions before choosing an upgrade path.")
	}
	n := 0
	for _, item := range p.Items {
		if only == 0 {
			writeNewsHeading(w, item)
		}
		for _, s := range item.Steps {
			n++
			if only != 0 && n != only {
				continue
			}
			if only != 0 {
				fmt.Fprintf(w, "%s  (revision %d)\n", reportText(item.ID), item.Revision)
			}
			writeNewsStep(w, n, s, only != 0 || *verbose)
			if only != 0 && s.Issue != "" {
				return errors.New("resolve this blocker and regenerate the plan")
			}
		}
	}
	if only > n {
		return errors.New("unknown step")
	}
	if only == 0 {
		fmt.Fprintln(w, "\nNo packages changed or news marked read. Use --verbose for full text and every proposed action.")
	}
	return nil
}

func writeNewsHeading(w io.Writer, item news.Guidance) {
	fmt.Fprintf(w, "\n%s  (revision %d)  %s\n", reportText(item.ID), item.Revision, reportText(item.Title))
	for _, rule := range []struct {
		label  string
		values []string
	}{{"Architecture", item.Keywords}, {"Profile", item.Profiles}, {"Installed", item.Installed}} {
		if len(rule.values) > 0 {
			fmt.Fprintf(w, "  %s  %s\n", rule.label, reportText(strings.Join(rule.values, " or ")))
		}
	}
	if newsID.MatchString(item.ID) {
		fmt.Fprintf(w, "  Read in full with arise --pretend news display %s\n", item.ID)
	}
}

func writeNewsStep(w io.Writer, n int, s news.Step, full bool) {
	fmt.Fprintf(w, "  %d. Line %d", n, s.First)
	if s.Last != s.First {
		fmt.Fprintf(w, "–%d", s.Last)
	}
	if s.Kind == "review" {
		fmt.Fprintln(w, "  Review manually")
		for line := range strings.SplitSeq(s.Text, "\n") {
			fmt.Fprintln(w, "     "+reportText(line))
			if !full {
				break
			}
		}
		return
	}
	fmt.Fprintln(w, "  "+previewCommand(s))
	if s.Issue != "" {
		fmt.Fprintln(w, "     Blocked  "+reportText(s.Issue))
		return
	}
	fmt.Fprintf(w, "     %s proposed\n", reportCount(len(s.Actions), "package change"))
	if full {
		for _, action := range s.Actions {
			fmt.Fprintln(w, "     "+reportText(action))
		}
	}
}

var newsID = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}-[A-Za-z0-9_.+-]+$`)

// Retain operator-selected inputs. No environment or arbitrary CLI flags
// are copied into the export. The fingerprint checks the execution context.
func newsReviewGuard() (string, error) {
	var b strings.Builder
	b.WriteString("arise")
	for _, name := range []string{"repo", "db", "vdb-dir", "world-file", "portage-config-root", "backtrack"} {
		f := flag.Lookup(name)
		value := f.Value.String()
		if value == f.DefValue {
			continue
		}
		if strings.ContainsAny(value, "\n\r") {
			return "", fmt.Errorf("cannot export multiline --%s", name)
		}
		fmt.Fprintf(&b, " --%s='%s'", name, strings.ReplaceAll(value, "'", "'\\''"))
	}
	return b.String(), nil
}

// The shell invokes only the checked, read-only planner. Article text is
// displayed by Arise, never interpolated into the script or passed to sh.
func (p newsPlan) script() ([]byte, error) {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n# Review only. Each step rechecks the original inputs and runs a native preview.\n")
	command, err := newsReviewGuard()
	if err != nil {
		return nil, err
	}
	guard := command + " news plan --check-sha256 " + p.Digest
	if p.Since != "" {
		guard += " --since " + p.Since
	}
	if p.Item != "" {
		if !newsID.MatchString(p.Item) {
			return nil, errors.New("unsafe item ID for export")
		}
		guard += " --item " + p.Item
	}
	n := 0
	for _, item := range p.Items {
		if !newsID.MatchString(item.ID) {
			return nil, errors.New("unsafe news ID for export")
		}
		for _, s := range item.Steps {
			n++
			fmt.Fprintf(&b, "\n# %s revision %d lines %d-%d\n", item.ID, item.Revision, s.First, s.Last)
			if s.Kind != "review" {
				fmt.Fprintf(&b, "# %s\n", previewCommand(s))
			}
			fmt.Fprintf(&b, "%s --step %d || exit 1\n", guard, n)
			if s.Kind == "review" {
				b.WriteString("printf '%s\\n' 'Read the conditions. Type reviewed to continue with previews or stop here.' || exit 1\nIFS= read -r reply || exit 2\n[ \"$reply\" = reviewed ] || exit 2\n")
			}
		}
	}
	if n == 0 {
		return nil, errors.New("no matching steps to export")
	}
	return []byte(b.String()), nil
}

func (p newsPlan) export(path string) error {
	data, err := p.script()
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, root := range []string{*repoPath, *vdbDir, commandStatePath("/var/lib/gentoo/news")} {
		root, err = filepath.Abs(root)
		if err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(root)
		if os.IsNotExist(err) {
			real = root
		} else if err != nil {
			return err
		}
		if rel, err := filepath.Rel(real, dir); err != nil || filepath.IsLocal(rel) {
			return errors.New("export outside the repository, installed database, and news state")
		}
	}
	f, err := os.CreateTemp(dir, ".arise-review-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := durablefile.Finish(f, data, 0600); err != nil {
		return err
	}
	return os.Link(f.Name(), filepath.Join(dir, filepath.Base(path)))
}
