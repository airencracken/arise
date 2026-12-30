package bugzilla

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.org/"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestPackageSearch(t *testing.T) {
	q := Query{Kind: "package", Text: "x11-libs/gtk+-2.24.33-r4", Limit: 2}
	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		v := r.URL.Query()
		if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.Host != "bugs.gentoo.org" || r.URL.Path != "/rest/bug" || r.Body != nil || v.Get("limit") != "3" || v.Get("bug_status") != "__open__" || strings.Contains(r.URL.String(), "2.24") {
			t.Fatal(r)
		}
		re := regexp.MustCompile(v.Get("v1"))
		for name, want := range map[string]bool{"=x11-libs/gtk+-2.24.33-r4": true, "x11-libs/gtk+: issue": true, "x11-libs/gtk+-doc": false, "x11-libs/gtk": false, "other-x11-libs/gtk+": false} {
			if re.MatchString(name) != want {
				t.Fatal(name)
			}
		}
		return response(200, `{"bugs":[
			{"id":1,"is_open":true,"status":"NEW","summary":"x11-libs/gtk+-2.24.33-r40","last_change_time":"2026-12-30T11:02:00Z","version_match":true},
			{"id":2,"is_open":true,"status":"NEW","summary":"=x11-libs/gtk+-2.24.33-r4: fails","last_change_time":"2026-12-02T11:02:00Z","url":"https://example.org"},
			{"id":3,"is_open":true,"status":"NEW","summary":"x11-libs/gtk+","last_change_time":"2026-11-23T11:02:00Z"}]}`), nil
	})
	got, err := Search(t.Context(), rt, q)
	if err != nil || !got.More || len(got.Bugs) != 2 || got.Bugs[0].URL != "https://bugs.gentoo.org/2" || !got.Bugs[0].VersionMatch || got.Bugs[1].VersionMatch {
		t.Fatal(got, err)
	}
}

func TestLiteralSearch(t *testing.T) {
	for kind, field := range map[string]string{"summary": "short_desc", "comments": "longdesc"} {
		q := Query{Kind: kind, Text: "@changed-deps &limit=999+%", All: true, Limit: 100}
		got, err := Search(t.Context(), roundTrip(func(r *http.Request) (*http.Response, error) {
			v := r.URL.Query()
			if v.Get("v1") != q.Text || v.Get("o1") != "substring" || v.Get("f1") != field || v.Has("bug_status") || v.Get("limit") != "101" {
				t.Fatal(v)
			}
			return response(200, `{"bugs":[]}`), nil
		}), q)
		if err != nil || got.Bugs == nil || len(got.Bugs) != 0 || got.More {
			t.Fatal(got, err)
		}
	}
}

func TestSearchRejectsBadResponses(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{200, `{}`}, {200, `{"error":true,"bugs":[]}`}, {200, `{"bugs":[{}]}`}, {200, `{"bugs":[]}garbage`},
		{200, strings.Repeat(" ", 1<<20) + `{"bugs":[]}`}, {429, ""}, {503, ""}, {302, ""},
		{200, `{"bugs":[{"id":3,"status":"RESOLVED","summary":"wrong bug","last_change_time":"2026-12-30T00:00:00Z"}]}`},
	} {
		calls := 0
		_, err := Search(t.Context(), roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			return response(tc.status, tc.body), nil
		}), Query{Kind: "id", Text: "42", Limit: 1})
		if err == nil || calls != 1 {
			t.Fatalf("status=%d bytes=%d calls=%d err=%v", tc.status, len(tc.body), calls, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Search(ctx, roundTrip(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() }), Query{Kind: "id", Text: "42", Limit: 1})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
