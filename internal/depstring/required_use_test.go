package depstring

import "testing"

func TestRequiredUseData(t *testing.T) {
	for _, s := range []string{"", "^^ ( a b ) !debug? ( || ( x !y ) ) ?? ( java@8 foo-bar foo_bar gtk+ )", "!flag"} {
		if _, err := ParseRequiredUse(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"${PYTHON_REQUIRED_USE}", "cat/pkg", "!!bad", "!bad/name? ( x )", "flag? ( !bad$ )", "^^ ( a", "a\x00b", "( )", "|| ( )", "^^ ( )", "?? ( )", "off? ( )", "a? (b )", "||( a b )", "a? ( b)"} {
		if _, err := ParseRequiredUse(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestInactiveDependencyChoice(t *testing.T) {
	for _, raw := range []string{"|| ( off? ( cat/a ) )", "|| ( off? ( cat/a ) cat/b )", "|| ( !on? ( cat/a ) cat/b )"} {
		node, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if sat, _ := Satisfy(node, nil, map[string]bool{"on": true}); sat {
			t.Errorf("%q was satisfied without any installed package", raw)
		}
	}
}

func TestBuiltRequiredUse(t *testing.T) {
	metadata := map[string]string{"IUSE": "+ssl", "REQUIRED_USE": "!ssl"}
	if err := CheckBuiltRequiredUse(metadata); err == nil {
		t.Error("missing USE accepted")
	}
	metadata["USE"] = ""
	if err := CheckBuiltRequiredUse(metadata); err != nil {
		t.Fatal(err)
	}
	metadata["USE"] = "enabled"
	metadata["REQUIRED_USE"] = "enabled"
	if err := CheckBuiltRequiredUse(metadata); err == nil {
		t.Error("USE alone declared an unknown flag")
	}
	metadata["IUSE_EFFECTIVE"] = "ssl enabled"
	if err := CheckBuiltRequiredUse(metadata); err != nil {
		t.Fatal(err)
	}
}
