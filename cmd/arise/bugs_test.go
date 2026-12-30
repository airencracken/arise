package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/gentooling/bugzilla"
)

type bugTransport func(*http.Request) (*http.Response, error)

func (f bugTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const bugFixture = `{"bugs":[{"id":739908,"summary":"sys-apps/portage: @changed-deps\u001b[2J\n","component":"Core","severity":"normal","status":"RESOLVED","resolution":"FIXED","is_open":false,"last_change_time":"2020-11-22T00:00:00Z"}]}`

func TestBugsCommand(t *testing.T) {
	rt := bugTransport(func(r *http.Request) (*http.Response, error) {
		if r.UserAgent() != "Arise (https://github.com/airencracken/arise)" || r.URL.Query().Get("id") != "739908" || r.URL.Query().Has("bug_status") {
			t.Fatal(r)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(bugFixture))}, nil
	})
	var out bytes.Buffer
	if err := runBugs(t.Context(), &out, []string{"739908"}, rt); err != nil || strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "Core") || !strings.Contains(out.String(), "RESOLVED FIXED") || !strings.Contains(out.String(), "https://bugs.gentoo.org/739908") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	var doc struct {
		Schema string
		bugzilla.Result
	}
	if err := runBugs(t.Context(), &out, []string{"--json", "739908"}, rt); err != nil || json.Unmarshal(out.Bytes(), &doc) != nil || doc.Schema != "arise.bugs.v1" || len(doc.Bugs) != 1 || doc.Bugs[0].ID != 739908 || doc.Query.Kind != "id" {
		t.Fatal(err, out.String())
	}
}

func TestInvalidBugsQueryStaysOffline(t *testing.T) {
	for _, args := range [][]string{nil, {"--limit", "0", "cat/pkg"}, {"--limit", "101", "cat/pkg"}, {"--limit", "1", "--limit", "1", "cat/pkg"}, {"--comments", " x "}, {"--search", "foo\nbar"}, {"--all", "123"}, {"sys-apps/portage", "foo"}, {"--search", "example", "--comments", "other"}, {"bad/atom;whoami"}, {"--tui"}, {"--search"}, {"0"}, {"--output", "foo"}} {
		if err := runBugs(t.Context(), io.Discard, args, bugTransport(func(*http.Request) (*http.Response, error) { t.Fatalf("request for %v", args); return nil, nil })); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestBuildBugHintsOptIn(t *testing.T) {
	phase := &rebuild.PhaseError{Package: "cat/private-2.31", Phase: "src_compile", LogFile: "/home/test/secret", Output: []string{"secret log content"}, Err: errors.New("secret")}
	wrapped := fmt.Errorf("failed: %w", phase)
	calls := 0
	rt := bugTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 4*time.Second || !strings.Contains(r.URL.Query().Get("v1"), "cat/private") || strings.Contains(r.URL.String(), "secret") || strings.Contains(r.URL.String(), "2.31") {
			t.Fatal(r)
		}
		return nil, errors.New("unavailable")
	})
	var out bytes.Buffer
	buildBugHints(t.Context(), &out, wrapped, false, rt)
	if calls != 0 || !strings.Contains(out.String(), "arise bugs --all cat/private-2.31") {
		t.Fatal(calls, out.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	buildBugHints(ctx, &out, wrapped, true, rt)
	buildBugHints(t.Context(), &out, errors.New("not a phase"), true, rt)
	buildBugHints(t.Context(), &out, &rebuild.PhaseError{Package: "cat/pkg-1", Phase: "pkg_postinst"}, true, rt)
	buildBugHints(t.Context(), &out, &rebuild.PhaseError{Package: "cat/pkg;id", Phase: "src_test"}, true, rt)
	if calls != 0 {
		t.Fatal(calls)
	}
	out.Reset()
	buildBugHints(t.Context(), &out, wrapped, true, rt)
	if calls != 1 || !strings.Contains(out.String(), "lookup unavailable") || strings.Contains(out.String(), "secret") {
		t.Fatal(calls, out.String())
	}
}

func TestBugHintsAndLimit(t *testing.T) {
	phase := &rebuild.PhaseError{Package: "cat/tool-1", Phase: "src_install", Err: errors.New("exit 1")}
	var out bytes.Buffer
	buildBugHints(t.Context(), &out, phase, true, bugTransport(func(req *http.Request) (*http.Response, error) {
		var rows []string
		for _, i := range []int{1, 2, 3, 4} {
			rows = append(rows, fmt.Sprintf(`{"id":%d,"summary":"cat/tool-%d fails","status":"NEW","is_open":true,"last_change_time":"2026-12-30T12:00:00Z"}`, i, i))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"bugs":[` + strings.Join(rows, ",") + `]}`))}, nil
	}))
	if strings.Count(out.String(), "https://bugs.gentoo.org/") != 3 || strings.Contains(out.String(), "tool-4") {
		t.Fatal(out.String())
	}
	if got := bugHeading(bugzilla.Result{Bugs: make([]bugzilla.Bug, 1), More: true}); !strings.Contains(got, "latest 1 match,") {
		t.Fatal(got)
	}
}
