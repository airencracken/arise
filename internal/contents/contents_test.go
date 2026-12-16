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
