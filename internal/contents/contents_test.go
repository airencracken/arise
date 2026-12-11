package contents

import "testing"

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
