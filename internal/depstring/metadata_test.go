package depstring

import "testing"

func TestLicenseNames(t *testing.T) {
	domain := map[string]bool{"a": true}
	names, err := LicenseNames("MIT || ( a? ( BSD ) !a? ( MIT ISC ) )", domain)
	if err != nil || len(names) != 3 || names[0] != "MIT" || names[1] != "BSD" || names[2] != "ISC" {
		t.Fatalf("%v: %v", names, err)
	}
	for _, bad := range []string{"MIT b? ( ISC )", "BSD a? ( ../bad )", "MIT || ( BSD"} {
		if got, err := LicenseNames(bad, domain); err == nil || got != nil {
			t.Errorf("partial names for %q: %v, %v", bad, got, err)
		}
	}
}
