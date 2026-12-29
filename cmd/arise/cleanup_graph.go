package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
)

var graphFormat string

func init() {
	flag.Func("graph", "export a depclean preview as dot or mermaid", setGraphFormat)
}

func setGraphFormat(value string) error {
	if graphFormat != "" || value != "dot" && value != "mermaid" {
		return fmt.Errorf("specify --graph once with dot or mermaid")
	}
	graphFormat = value
	return nil
}

func cleanupGraphOptions(cmd string, args []string) ([]string, error) {
	if cmd == "depclean" {
		var rest []string
		for i := 0; i < len(args); i++ {
			value, ok := strings.CutPrefix(args[i], "--graph=")
			if args[i] == "--graph" && i+1 < len(args) {
				i++
				value, ok = args[i], true
			}
			if !ok && args[i] != "--graph" {
				rest = append(rest, args[i])
				continue
			}
			if err := setGraphFormat(value); err != nil {
				return nil, err
			}
		}
		args = rest
	}
	if graphFormat != "" && (cmd != "depclean" || !*pretend || *jsonOutput || *savePlan != "" || *approvePlan != "" || *approvePlanSHA256 != "") {
		return nil, fmt.Errorf("--graph requires --pretend depclean without JSON, saved plans, or approvals")
	}
	return args, nil
}

type graphEdge struct{ from, to, kind string }

type cleanupViewKey struct{}

func previewEdges(ctx context.Context, g *planvalidate.CleanupGraph, elf map[string][]string) []graphEdge {
	if ctx.Value(cleanupViewKey{}) == true {
		return collectCleanupEdges(g, elf)
	}
	return cleanupEdges(g, elf)
}
func cleanupEdges(g *planvalidate.CleanupGraph, elf map[string][]string) []graphEdge {
	if graphFormat == "" {
		return nil
	}
	return collectCleanupEdges(g, elf)
}

func collectCleanupEdges(g *planvalidate.CleanupGraph, elf map[string][]string) []graphEdge {
	var edges []graphEdge
	g.VisitCleanupEdges(elf, func(src, dst, kind string) {
		if src != dst {
			edges = append(edges, graphEdge{src, dst, kind})
		}
	})
	sort.Slice(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.from != b.from {
			return a.from < b.from
		}
		if a.to != b.to {
			return a.to < b.to
		}
		return a.kind < b.kind
	})
	return edges
}

func writeCleanupGraph(w io.Writer, p cleanupPlan, format string) error {
	if p.Blocker != "" {
		return fmt.Errorf("incomplete cleanup: %s", p.Blocker)
	}
	kind := map[string]string{}
	// In a full preview, omit the potentially huge unrelated retained graph.
	for _, row := range p.Protected {
		if p.Scope == "installed" {
			continue
		}
		kind[row.CPV] = "keep"
	}
	for _, row := range p.Results {
		k := "remove"
		for _, raw := range p.Deselect {
			if portage.PackageAtomMatches(raw, row.CPV, historySlot(row.Slot, row.Subslot), row.Repository) {
				k = "selected"
				break
			}
		}
		kind[row.CPV] = k
	}
	var edges []graphEdge
	for _, e := range p.edges {
		if kind[e.from] == "" && kind[e.to] == "" {
			continue
		}
		if len(edges) > 0 && edges[len(edges)-1] == e {
			continue
		}
		edges = append(edges, e)
	}
	for _, e := range edges {
		if kind[e.from] == "" {
			kind[e.from] = "retained"
		}
		if kind[e.to] == "" {
			kind[e.to] = "retained"
		}
	}
	for _, row := range p.Protected {
		if kind[row.CPV] != "" {
			kind[row.CPV] = "keep"
		}
	}
	var names []string
	for name := range kind {
		names = append(names, name)
	}
	sort.Strings(names)
	ids := map[string]int{}
	for i, name := range names {
		ids[name] = i
	}
	var out strings.Builder
	colors := map[string]string{"keep": "#b7e4c7", "remove": "#ffe3a3", "selected": "#ffb3b3", "retained": "#cde4ff"}
	switch format {
	case "dot":
		out.WriteString("digraph cleanup {\n  rankdir=LR;\n  node [shape=box style=filled];\n")
		for i, name := range names {
			fmt.Fprintf(&out, "  n%d [label=%q fillcolor=%q];\n", i, name+" ["+kind[name]+"]", colors[kind[name]])
		}
		for _, e := range edges {
			fmt.Fprintf(&out, "  n%d -> n%d [label=%q];\n", ids[e.from], ids[e.to], e.kind)
		}
		out.WriteString("}\n")

	case "mermaid":
		out.WriteString("flowchart LR\n")
		for _, k := range []string{"selected", "remove", "keep", "retained"} {
			fmt.Fprintf(&out, "  classDef %s fill:%s,stroke:#334155,color:#111827\n", k, colors[k])
		}
		for i, name := range names {
			var safe strings.Builder
			for _, c := range name {
				if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/_+-.", c) {
					safe.WriteRune(c)
				} else {
					fmt.Fprintf(&safe, "#%d;", c)
				}
			}
			fmt.Fprintf(&out, "  n%d[\"%s (%s)\"]:::%s\n", i, safe.String(), kind[name], kind[name])
		}
		for _, e := range edges {
			fmt.Fprintf(&out, "  n%d -->|%s| n%d\n", ids[e.from], e.kind, ids[e.to])
		}

	default:
		return fmt.Errorf("unsupported graph format")
	}
	_, err := io.WriteString(w, out.String())
	return err
}
