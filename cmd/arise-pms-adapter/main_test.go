package main

import (
	"strings"
	"testing"
)

func TestAdapter(t *testing.T) {
	var out strings.Builder
	input := `{"id":1,"eapi":"7","op":"compare","args":["01","1-r0"]}
{"id":2,"eapi":"8","op":"match","args":["=cat/pkg-2*","20"]}
{"id":3,"eapi":"9","op":"package","args":["a-"]}`
	want := `{"id":1,"got":"0"}
{"id":2,"got":"false"}
{"id":3,"got":"true"}
`
	if err := run(strings.NewReader(input), &out); err != nil || out.String() != want {
		t.Fatalf("%v %s", err, out.String())
	}
	for _, bad := range []string{`{`, `{"op":"compare","eapi":"8","id":1}`, `{"id":2,"op":"use","args":["x"],"eapi":"09"}`, `{"id":3,"eapi":"7","op":"other","args":["x"]}`, `{"id":4,"eapi":"7","op":"use","args":["x"],"want":true}`} {
		out.Reset()
		if err := run(strings.NewReader(bad), &out); err == nil || out.Len() != 0 {
			t.Errorf("accepted %s", bad)
		}
	}
}
