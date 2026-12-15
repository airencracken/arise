package eapi

import "testing"

func TestPMSEAPIIdentity(t *testing.T) {
	for _, name := range []string{"", "00", "09", "+7", " 8", "8\n", "9.0", "10", "99999999999999999999999999", "paludis-1", "custom"} {
		if got := Lookup(name); got != (Features{}) {
			t.Errorf("unknown EAPI %q supplied features %+v", name, got)
		}
	}
	for _, name := range []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"} {
		f := Lookup(name)
		if !f.Known || f.Executable != (name == "7" || name == "8" || name == "9") {
			t.Errorf("EAPI %q: %+v", name, f)
		}
	}
}
