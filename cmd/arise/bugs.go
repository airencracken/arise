package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/gentooling/bugzilla"
)

func bugClient(transport http.RoundTripper) bugzilla.Client {
	return bugzilla.Client{Transport: transport, UserAgent: "Arise (https://github.com/airencracken/arise)"}
}

func parseBugs(args []string) (bugzilla.Query, bool, error) {
	q := bugzilla.Query{Limit: 20}
	machine := *jsonOutput
	limited := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--json":
			machine = true
		case arg == "--all":
			q.All = true
		case arg == "--limit" && !limited && i+1 < len(args):
			i++
			limited = true
			n, err := strconv.Atoi(args[i])
			if err != nil {
				return q, machine, errors.New("expected --limit 1 to 100")
			}
			q.Limit = n
		case (arg == "--search" || arg == "--comments") && q.Kind == "" && i+1 < len(args):
			q.Kind = "summary"
			if arg == "--comments" {
				q.Kind = "comments"
			}
			i++
			q.Text = args[i]
		case !strings.HasPrefix(arg, "-") && q.Kind == "":
			q.Kind = "package"
			q.Text = strings.TrimPrefix(arg, "=")
			if _, err := strconv.Atoi(arg); err == nil {
				q.Kind = "id"
			}
		default:
			return q, machine, fmt.Errorf("unexpected %q. Try arise help bugs", arg)
		}
	}
	if q.Kind == "" {
		return q, machine, errors.New("choose a package, bug number, --search TEXT or --comments TEXT. Try arise help bugs")
	}
	if q.Kind == "id" {
		if limited || q.All {
			return q, machine, errors.New("a bug number needs no --limit or --all")
		}
		q.All = true
		q.Limit = 1
	}
	err := q.Validate()
	if errors.Is(err, bugzilla.ErrInvalidPackage) {
		err = fmt.Errorf("%w. Use --search TEXT for a title search", err)
	}
	return q, machine, err
}

func bugHeading(result bugzilla.Result) string {
	q := result.Query
	if q.Kind == "id" {
		return "Gentoo Bugzilla"
	}
	scope := "open"
	if q.All {
		scope = "open and closed"
	}
	what := map[string]string{"summary": "titles", "comments": "comments", "package": "package titles"}[q.Kind]
	count := fmt.Sprintf("%d matches", len(result.Bugs))
	if len(result.Bugs) == 1 {
		count = "1 match"
	}
	if result.More {
		count = "latest " + count + ", more available"
	}
	return fmt.Sprintf("Gentoo Bugzilla  ·  %s  ·  %s  ·  %s  ·  %s", q.Text, what, scope, count)
}

func bugStatus(b bugzilla.Bug) string {
	state := b.Status
	if b.Resolution != "" {
		state += " " + b.Resolution
	}
	if b.VersionMatch {
		state += "  version in title"
	}
	return reportText(state)
}

func writeBugs(w io.Writer, result bugzilla.Result, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(struct {
			Schema string `json:"schema"`
			bugzilla.Result
		}{"arise.bugs.v1", result})
	}
	var out strings.Builder
	fmt.Fprintln(&out, bugHeading(result))
	for _, b := range result.Bugs {
		fmt.Fprintf(&out, "\n#%d  %s\n  %s  ·  %s  ·  %s  ·  updated %s UTC\n  %s\n",
			b.ID, reportText(b.Summary), bugStatus(b), reportText(b.Severity), reportText(b.Component), b.Changed.UTC().Format(time.DateTime), b.URL)
	}
	if len(result.Bugs) == 0 && !result.Query.All {
		fmt.Fprintln(&out, "Try --all to include closed reports.")
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func runBugs(ctx context.Context, w io.Writer, args []string, transport http.RoundTripper) error {
	q, machine, err := parseBugs(args)
	if err != nil {
		return err
	}
	result, err := bugClient(transport).Search(ctx, q)
	if err != nil {
		return err
	}
	return writeBugs(w, result, machine)
}

// Only the first failing source build is eligible. Never infer a search
// string from a log, error message, or a shell command.
func buildBugHints(ctx context.Context, w io.Writer, err error, enabled bool, transport http.RoundTripper) {
	var phase *rebuild.PhaseError
	if !errors.As(err, &phase) || !strings.HasPrefix(phase.Phase, "src_") || ctx.Err() != nil {
		return
	}
	q := bugzilla.Query{Kind: "package", Text: phase.Package, Limit: 20}
	if q.Validate() != nil {
		return
	}
	if enabled {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		result, lookupErr := bugClient(transport).Search(ctx, q)
		if lookupErr != nil {
			fmt.Fprintln(w, "  Bug lookup unavailable:", lookupErr)
		} else if len(result.Bugs) == 0 {
			fmt.Fprintln(w, "  No open Gentoo bug titles matched this package.")
		} else {
			fmt.Fprintln(w, "  Possibly related open Gentoo bugs (title matches only)")
			for _, b := range result.Bugs[:min(3, len(result.Bugs))] {
				fmt.Fprintf(w, "    %s  %s\n", b.URL, reportText(b.Summary))
			}
		}
	}
	fmt.Fprintln(w, "  Search Gentoo Bugzilla online with arise bugs --all "+phase.Package)
}
