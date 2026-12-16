package main

import (
	"strings"
	"testing"
)

func TestAdapter(t *testing.T) {
	var out strings.Builder
	input := `{"id":1,"eapi":"7","op":"compare","args":["01","1-r0"]}
{"id":2,"eapi":"8","op":"match","args":["=cat/pkg-2*","20"]}
{"id":3,"eapi":"9","op":"package","args":["a-"]}
{"id":4,"eapi":"9","op":"source-atom","args":["cat/pkg:2/2="]}
{"id":5,"eapi":"7","op":"slot-match","args":["cat/pkg:2/2=","2"]}
{"id":6,"eapi":"8","op":"use-match","args":["cat/pkg[!x?,y(+)]","x","x",""]}
{"id":7,"eapi":"8","op":"use-match","args":["cat/pkg[!x?,y(+)]","x","x","x"]}`
	want := `{"id":1,"got":"0"}
{"id":2,"got":"false"}
{"id":3,"got":"true"}
{"id":4,"got":"false"}
{"id":5,"got":"true"}
{"id":6,"got":"false"}
{"id":7,"got":"true"}
`
	if err := run(strings.NewReader(input), &out); err != nil || out.String() != want {
		t.Fatalf("%v %s", err, out.String())
	}
	for _, bad := range []string{`{"id":1,"eapi":"8","op":"use-match","args":["cat/pkg[x]","x","x"]}`, `{"id":1,"eapi":"8","op":"slot-match","args":["cat/pkg",":"]}`, `{`, `{"op":"compare","eapi":"8","id":1}`, `{"id":2,"op":"use","args":["x"],"eapi":"09"}`, `{"id":3,"eapi":"7","op":"other","args":["x"]}`, `{"id":4,"eapi":"7","op":"use","args":["x"],"want":true}`} {
		out.Reset()
		if err := run(strings.NewReader(bad), &out); err == nil || out.Len() != 0 {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestGroupAdapter(t *testing.T) {
	for _, tc := range []struct {
		op   string
		args []string
		want string
	}{
		{"license-files", []string{"|| ( a? ( MIT ) BSD )", "a", "BSD"}, "false"},
		{"license-files", []string{"|| ( a? ( MIT ) BSD )", "a", "MIT BSD"}, "true"},
		{"license-files", []string{"BSD a? ( ../bad )", "a", "BSD"}, "invalid"},
		{"license-syntax", []string{"a? ( b )", "a"}, "true"},
		{"required-use-syntax", []string{"a? ( b )", "a"}, "false"},
		{"license-match", []string{"|| ( a? ( MIT ) BSD )", "a", "", "MIT"}, "false"},
		{"license-match", []string{"MIT", "", "", ""}, "false"},
		{"license-match", []string{"MIT off? ( !BSD )", "off", "", "MIT"}, "invalid"},
		{"required-use", []string{"^^ ( a? ( b ) !a )", "a b", ""}, "true"},
		{"required-use", []string{"off? ( a )", "off", ""}, "invalid"},
	} {
		if got, err := evaluate(request{12, "9", tc.op, tc.args}); err != nil || got != tc.want {
			t.Errorf("%+v: %q %v", tc, got, err)
		}
	}
}
