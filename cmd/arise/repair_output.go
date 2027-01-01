package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func repairHints(items []repairSuggestion, targets []string, cfg resolve.ResolveConfig) []string {
	var hints []string
	for _, item := range items {
		var out strings.Builder
		switch item.Kind {
		case "stale-keyword-rule", "stale-use-rule":
			family, label := "package.accept_keywords", "keyword"
			if item.Kind == "stale-use-rule" {
				family, label = "package.use", "USE"
			}
			fmt.Fprintf(&out, "%s moved %s to %s.", reportText(item.Repository), reportText(item.PreviousPackage), reportText(item.Package))
			if item.Change == nil {
				fmt.Fprintf(&out, " Review %s for %s. No unique matching line could be confirmed.", family, reportText(item.PreviousPackage))
				break
			}
			if !item.Verified {
				fmt.Fprintf(&out, " Review the old %s rule at %s:%d.\n  Current  %s\n  Candidate  %s", label, reportText(item.Source.Path), item.Source.Line, reportText(item.Change.Before), reportText(item.Change.After))
				break
			}
			fmt.Fprintf(&out, " The old %s rule no longer applies.\n  Review   %s:%d\n  Replace  %s\n  With     %s",
				label, reportText(item.Source.Path), item.Source.Line, reportText(strings.Join(strings.Fields(item.Change.Before), " ")), reportText(strings.Join(strings.Fields(item.Change.After), " ")))
		case "update-consumer":
			fmt.Fprintf(&out, "Include %s in the update to refresh its dependency requirements.\n  Use the same paths and options, adding --pretend --oneshot --complete-graph --update and target %s.", reportText(item.Package), reportText(item.Package))
		case "keyword-exception", "keyword-exceptions":
			writeKeywordReview(&out, item, true)
		case "mask-exception":
			fmt.Fprintf(&out, "Review why %s is masked before considering an exception.", reportText(item.Selected))
			if item.Source.Reason != "" {
				fmt.Fprintf(&out, "\n  Reason  %s", reportText(item.Source.Reason))
			}
			if item.Source.Rule != "" {
				fmt.Fprintf(&out, "\n  Mask  %s  %s", reportText(item.Source.Rule), reportText(item.Source.Path))
			}
			fmt.Fprintf(&out, "\n  Proposed exception in %s  %s", item.Change.Family, reportText(item.Change.After))
		case "intermediate-upgrade":
			out.WriteString("An intermediate upgrade can satisfy the build dependencies.\n  Keep the same root and options. Preview each stage again after the previous one finishes.")
			for i, stage := range item.Stages {
				fmt.Fprintf(&out, "\n  Stage %d  --pretend --oneshot --complete-graph  %s", i+1, reportText(strings.Join(stage, " ")))
			}
		}
		if item.Verified {
			writeRepairImpact(&out, item)
		} else if item.Status == "unverified" {
			out.WriteString("\n  Could not verify a plan with this change alone.")
			if item.RemainingConflict != "" {
				fmt.Fprintf(&out, "\n  Still blocked by  %s", reportText(item.RemainingConflict))
			}
		} else if item.Status == "not-checked" {
			out.WriteString("\n  This change has not been tested.")
		}
		if item.Verified && (item.Change != nil || len(item.Changes) > 0) {
			out.WriteString("\n  " + keywordPreviewCommand(targets, cfg))
		}
		hints = append(hints, out.String())
	}
	return hints
}

func writeRepairImpact(out *strings.Builder, item repairSuggestion) {
	p := item.Impact
	out.WriteString("\n  Verified preview")
	if item.Selected != "" {
		fmt.Fprintf(out, " with %s", reportText(item.Selected))
	}
	fmt.Fprintf(out, "  |  %s  |  %s", reportCount(p.Installs, "install"), reportCount(p.Removals, "removal"))
	if d := p.Deferred; d != nil {
		fmt.Fprintf(out, "  |  %s", reportCount(len(d.Packages), "deferred update"))
	}
	if len(p.Removed) > 0 {
		fmt.Fprintf(out, "\n  Would remove  %s", reportText(strings.Join(p.Removed, ", ")))
	}
	for _, d := range p.Downgrades {
		fmt.Fprintf(out, "\n  Downgrade  %s", reportText(d))
	}
	if warning := existingIssueWarning(&planvalidate.ValidationResult{PreExisting: p.Existing}); warning != "" {
		out.WriteString("\n  " + warning)
	}
}

func writeKeywordReview(out *strings.Builder, item repairSuggestion, commands bool) {
	changes := item.Changes
	if item.Change != nil {
		changes = []policyChange{*item.Change}
		fmt.Fprintf(out, "Review testing keywords for %s.", reportText(item.Selected))
	} else {
		fmt.Fprintf(out, "Review these %d testing keyword exceptions together.", len(changes))
	}
	for _, change := range changes {
		if change.RequiredBy != "" {
			fmt.Fprintf(out, "\n  %s needs %s", reportText(change.RequiredBy), reportText(change.Package))
		}
	}
	if commands {
		if cmd := keywordAppendCommand(*portageConfigRoot, item.Package, changes); cmd != "" {
			fmt.Fprintf(out, "\n  To accept only these versions, run\n  %s", cmd)
			return
		}
	}
	out.WriteString("\n  package.accept_keywords")
	for _, change := range changes {
		fmt.Fprintf(out, "\n    %s", reportText(change.After))
	}
}

// Render one append for the entire verified set. Never suggest a redirect
// to a symlink, a special file, or a path changed by terminal escaping.
func keywordAppendCommand(root, cp string, changes []policyChange) string {
	if !filepath.IsAbs(root) || reportText(root) != root || reportText(cp) != cp || len(changes) == 0 {
		return ""
	}
	path := filepath.Join(root, "package.accept_keywords")
	info, err := os.Lstat(path)
	var cmd strings.Builder
	if os.IsNotExist(err) || err == nil && info.IsDir() {
		if err != nil {
			fmt.Fprintf(&cmd, "mkdir -p -- %s && ", shellArgument(path))
		}
		path = filepath.Join(path, filepath.Base(cp))
		info, err = os.Lstat(path)
	}
	if err != nil && !os.IsNotExist(err) || err == nil && !info.Mode().IsRegular() {
		return ""
	}
	cmd.WriteString("printf '%s\\n'")
	if info != nil && info.Size() != 0 {
		// Also separate the first rule from an unterminated last line.
		cmd.WriteString(" ''")
	}
	for _, change := range changes {
		if reportText(change.After) != change.After {
			return ""
		}
		if len(changes) > 1 {
			cmd.WriteString(" \\\n   ")
		}
		cmd.WriteString(" " + shellArgument(change.After))
	}
	cmd.WriteString(" >> " + shellArgument(path))
	return cmd.String()
}
