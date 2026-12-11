package depstring

import "testing"

func TestRequiredUseData(t *testing.T) {
	for _, s := range []string{"", "^^ ( a b ) !debug? ( || ( x !y ) ) ?? ( java@8 foo-bar foo_bar gtk+ )", "!flag"} {
		if _, err := ParseRequiredUse(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"${PYTHON_REQUIRED_USE}", "cat/pkg", "!!bad", "!bad/name? ( x )", "flag? ( !bad$ )", "^^ ( a", "a\x00b"} {
		if _, err := ParseRequiredUse(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
