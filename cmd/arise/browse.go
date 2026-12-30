package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// The CLI and the optional dashboard consume the same read-only inventory.
// JSON carries the underlying evidence independently of terminal formatting.
type browseRow struct {
	Name   string         `json:"name"`
	Status string         `json:"status"`
	Data   map[string]any `json:"data"`
	text   string
	owner  string
}
type browseList struct {
	title, summary, column string
	rows                   []browseRow
	incomplete             bool
}

func (p *browseList) add(name, status, text string, data map[string]any) *browseRow {
	p.rows = append(p.rows, browseRow{Name: name, Status: status, text: text, Data: data})
	return &p.rows[len(p.rows)-1]
}

func runBrowse(ctx context.Context, w io.Writer, cmd string, args []string) error {
	var without, set string
	var retire bool
	query, flag, scope := "", "", ""
	machine, detail, fetch := *jsonOutput, *verbose, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case cmd == "slots" && arg == "--retire" && !retire:
			retire = true
		case arg == "--json":
			machine = true
		case arg == "--verbose":
			detail = true
		case (cmd == "commands" || cmd == "libraries") && arg == "--package" && i+1 < len(args) && scope == "":
			i++
			scope = args[i]
			if a, err := atom.ParsePackageAtom(scope); err != nil || a.Category == "" || a.CP() != scope {
				return fmt.Errorf("--package expects category/package")
			}
		case cmd == "overlays" && arg == "--set" && set == "" && i+1 < len(args):
			i++
			set = args[i]
			if !setName.MatchString(set) {
				return fmt.Errorf("--set expects @NAME")
			}
		case cmd == "overlays" && arg == "--without" && without == "" && i+1 < len(args):
			i++
			without = args[i]
			if without == "" || strings.HasPrefix(without, "-") {
				return fmt.Errorf("--without expects one configured repository")
			}
		case cmd == "overlays" && arg == "--fetch":
			fetch = true
		case cmd == "use" && arg == "--flag" && i+1 < len(args) && flag == "":
			i++
			flag = args[i]
			if flag == "" || strings.HasPrefix(flag, "-") {
				return fmt.Errorf("expected a USE flag name")
			}
		case query == "" && arg != "" && !strings.HasPrefix(arg, "-"):
			query = arg
		default:
			return fmt.Errorf("unexpected %q. Try arise help %s", arg, cmd)
		}
	}
	if without != "" {
		if query != "" || fetch {
			return fmt.Errorf("--without takes one configured repository and cannot use a filter or --fetch")
		}
		return writeOverlayPlan(ctx, w, without, set, machine)
	}
	if set != "" {
		return fmt.Errorf("--set requires --without NAME")
	}
	if cmd == "sets" || cmd == "slots" {
		var p browseList
		var err error
		if cmd == "sets" {
			p, err = browseSets(query)
		} else if retire {
			p, err = browseRetirement(ctx, query)
		} else {
			p, err = browseSlots(ctx, query)
		}
		if err != nil {
			return err
		}
		return p.write(w, cmd, query, machine, detail || query != "")
	}
	p, err := loadBrowse(ctx, cmd, flag, scope, fetch)
	if err != nil {
		return err
	}
	return p.write(w, cmd, query, machine, detail || cmd == "alternatives" || flag != "")
}

func (p browseList) write(w io.Writer, cmd, query string, machine, detail bool) error {
	rows := p.matches(query)
	if machine {
		return json.NewEncoder(w).Encode(map[string]any{"schema": "arise." + cmd + ".v1", "query": query, "summary": p.summary, "incomplete": p.incomplete, "items": rows})
	}
	out := bufio.NewWriter(w)
	fmt.Fprintln(out, reportText(p.summary))
	if len(rows) == 0 {
		fmt.Fprintln(out, "No matches.")
	}
	for _, r := range rows {
		fmt.Fprintf(out, "%-28s  %s\n", reportText(r.Name), reportText(r.Status))
		if detail || strings.EqualFold(r.Name, query) || len(rows) == 1 {
			for _, line := range strings.Split(strings.TrimSpace(r.text), "\n") {
				if line != "" {
					fmt.Fprintln(out, "  "+reportText(strings.TrimPrefix(line, "# ")))
				}
			}
		}
	}
	if !detail && len(rows) > 1 {
		fmt.Fprintln(out, "Use --verbose for details or narrow the search.")
	}
	return out.Flush()
}

func loadBrowse(ctx context.Context, cmd, flag, scope string, fetch bool) (browseList, error) {
	switch cmd {
	case "use":
		return browseUse(ctx, flag)
	case "alternatives":
		return browseAlternatives()
	case "overlays":
		if !fetch {
			return browseOverlays(ctx, nil)
		}
		catalog, err := fetchOverlayCatalog(ctx)
		if err != nil {
			return browseList{}, err
		}
		return browseOverlays(ctx, catalog)
	case "commands", "libraries":
		return browseFiles(ctx, cmd, scope)
	}
	return browseList{}, fmt.Errorf("unknown report")
}

func (p browseList) matches(query string) []browseRow {
	rows := make([]browseRow, 0)
	for _, r := range p.rows {
		if strings.EqualFold(r.Name, query) {
			rows = append(rows, r)
		}
	}
	if len(rows) > 0 {
		return rows
	}
	q := strings.ToLower(query)
	for _, r := range p.rows {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) || strings.Contains(strings.ToLower(r.text), q) {
			rows = append(rows, r)
		}
	}
	return rows
}
