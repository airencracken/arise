// Package bugzilla searches public Gentoo reports without credentials or uploads.
package bugzilla

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/airencracken/arise/internal/atom"
)

const endpoint = "https://bugs.gentoo.org/rest/bug"

type Query struct {
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	All   bool   `json:"all"`
	Limit int    `json:"limit"`
}

type Bug struct {
	ID           int       `json:"id"`
	Summary      string    `json:"summary"`
	Status       string    `json:"status"`
	Resolution   string    `json:"resolution"`
	Open         bool      `json:"is_open"`
	Severity     string    `json:"severity"`
	Component    string    `json:"component"`
	Changed      time.Time `json:"last_change_time"`
	URL          string    `json:"url"`
	VersionMatch bool      `json:"version_match"`
}

type Result struct {
	Query Query `json:"query"`
	Bugs  []Bug `json:"bugs"`
	More  bool  `json:"more"`
}

func (q Query) Validate() error {
	if q.Limit < 1 || q.Limit > 100 {
		return errors.New("use a limit between 1 and 100")
	}
	if !utf8.ValidString(q.Text) || len(q.Text) > 256 || strings.TrimSpace(q.Text) == "" || strings.IndexFunc(q.Text, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return errors.New("provide a printable search term of up to 256 bytes")
	}
	switch q.Kind {
	case "package":
		if _, _, _, err := atom.SplitCPV(q.Text); err != nil {
			return errors.New("expected category/package or category/package-version. Use --search TEXT for a title search")
		}
	case "id":
		id, err := strconv.ParseUint(q.Text, 10, 31)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != q.Text {
			return errors.New("expected a positive bug number")
		}
	case "summary", "comments":
		if utf8.RuneCountInString(strings.TrimSpace(q.Text)) < 3 {
			return errors.New("search for at least three characters")
		}
	default:
		return errors.New("unknown Bugzilla search mode")
	}
	return nil
}

func (q Query) params() url.Values {
	v := url.Values{"include_fields": {"id,summary,status,resolution,is_open,severity,component,last_change_time"}}
	if q.Kind == "id" {
		v.Set("id", q.Text)
		return v
	}
	if !q.All {
		v.Set("bug_status", "__open__")
	}
	v.Set("order", "changeddate DESC,bug_id DESC")
	v.Set("limit", strconv.Itoa(q.Limit+1))
	v.Set("f1", "short_desc")
	v.Set("o1", "substring")
	v.Set("v1", q.Text)
	switch q.Kind {
	case "package":
		cat, pn, _, _ := atom.SplitCPV(q.Text)
		// A gtk issue should not match gtk-doc. Keep the version local.
		v.Set("o1", "regexp")
		v.Set("v1", `(^|[^a-zA-Z0-9_+./-])`+regexp.QuoteMeta(cat+"/"+pn)+`($|-[0-9]|[^a-zA-Z0-9_+.-])`)
	case "comments":
		v.Set("f1", "longdesc")
	}
	return v
}

// Search never follows redirects. A lookup contains only the selected public
// package name, explicit search term or bug ID, and the search options.
func Search(ctx context.Context, transport http.RoundTripper, q Query) (Result, error) {
	result := Result{Query: q}
	if err := q.Validate(); err != nil {
		return result, err
	}
	timeout := 12 * time.Second
	if q.Kind == "comments" {
		timeout = 60 * time.Second
	}
	client := http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.params().Encode(), nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Arise (https://github.com/airencracken/arise)")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return result, errors.New("Gentoo Bugzilla timed out")
		}
		return result, errors.New("could not reach Gentoo Bugzilla. Check your network and TLS configuration")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		if resp.StatusCode == 429 {
			return result, errors.New("Gentoo Bugzilla rate limit reached. Try again later")
		}
		return result, fmt.Errorf("Gentoo Bugzilla returned HTTP %d", resp.StatusCode)
	}
	const maxSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return result, errors.New("incomplete Bugzilla response")
	}
	if len(body) > maxSize {
		return result, errors.New("Bugzilla response too large. Narrow the search")
	}
	var payload struct {
		Bugs  []Bug `json:"bugs"`
		Error bool  `json:"error"`
	}
	if json.Unmarshal(body, &payload) != nil || payload.Error || payload.Bugs == nil || len(payload.Bugs) > q.Limit+1 {
		return result, errors.New("invalid Bugzilla search response")
	}
	if q.Kind == "id" && (len(payload.Bugs) != 1 || strconv.Itoa(payload.Bugs[0].ID) != q.Text) {
		return result, errors.New("requested public bug not found")
	}
	var exact *regexp.Regexp
	if q.Kind == "package" {
		if _, _, ver, _ := atom.SplitCPV(q.Text); ver != "" {
			exact = regexp.MustCompile(`(^|[^a-zA-Z0-9_+./-])` + regexp.QuoteMeta(q.Text) + `($|[^a-zA-Z0-9_+.-])`)
		}
	}
	result.More = len(payload.Bugs) > q.Limit
	result.Bugs = payload.Bugs[:min(q.Limit, len(payload.Bugs))]
	for i := range result.Bugs {
		b := &result.Bugs[i]
		if b.ID <= 0 || b.Summary == "" || b.Status == "" || b.Changed.IsZero() || q.Kind != "id" && !q.All && !b.Open {
			return Result{}, errors.New("incomplete or unexpected Bugzilla record")
		}
		b.URL = "https://bugs.gentoo.org/" + strconv.Itoa(b.ID)
		b.VersionMatch = exact != nil && exact.MatchString(b.Summary)
	}
	if exact != nil {
		slices.SortStableFunc(result.Bugs, func(a, b Bug) int {
			if a.VersionMatch == b.VersionMatch {
				return 0
			}
			if a.VersionMatch {
				return -1
			}
			return 1
		})
	}
	return result, nil
}
