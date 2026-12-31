package contents

import (
	"strings"
	"testing"
)

func TestPathsKeepSignificantWhitespace(t *testing.T) {
	for _, tc := range []struct{ line, path, target string }{
		{"dir /directory ", "/directory ", ""},
		{"obj /a file  deadbeef 42  ", "/a file ", ""},
		{"sym /link  ->  a target  1", "/link ", " a target "},
		{"sym /link -> a target  d41d8cd98f00b204e9800998ecf8427e 2", "/link", "a target "},
	} {
		e, ok := ParseLine(tc.line)
		if !ok || e.Path != tc.path || e.LinkTarget != tc.target {
			t.Errorf("%q: %#v", tc.line, e)
		}
	}
}

func TestWalkDamagedInventory(t *testing.T) {
	text := "dir /a b\n\nobj /a b/name digest 1\nbad /record\ndir /later\n"
	var seen []string
	err := Walk(text, func(e Entry) { seen = append(seen, e.Path) })
	if err == nil || !strings.Contains(err.Error(), "line 4") || len(seen) != 2 || seen[0] != "/a b" || seen[1] != "/a b/name" {
		t.Fatalf("walk: %q %v", seen, err)
	}
	if got, err := Parse(text); err == nil || got != nil {
		t.Fatalf("published partial inventory: %#v, %v", got, err)
	}
}

func TestInPrefixKeepsOnlyPayloadNames(t *testing.T) {
	const prefix = "/opt/dev kit"
	const body = "dir /\ndir /opt\ndir /opt/dev kit\nobj /opt/dev kit/usr/foo bar hash 1\nsym /opt/dev kit/a -> /opt/dev kit/b 2\n"
	got, err := InPrefix(body, prefix)
	if err != nil || got != "obj /usr/foo bar hash 1\nsym /a -> /opt/dev kit/b 2\n" {
		t.Fatal(got, err)
	}
	for _, line := range []string{"obj /opt/dev kit-other/foo hash 1", "dir /opt/dev kit/../other", "obj /opt hash 1", "malformed"} {
		if got, err := InPrefix(body+line, prefix); err == nil || got != "" {
			t.Fatal(got, err)
		}
	}
}
