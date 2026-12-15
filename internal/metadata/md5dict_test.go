package metadata

import (
	"strings"
	"testing"
)

func TestPMSMD5Dict(t *testing.T) {
	sum := SourceDigest([]byte("source"))
	for _, bad := range []string{"", "bad", "name", "name " + sum, "name\t", "../bad\t" + sum, "default\t" + sum, "9bad\t" + sum, "name\t" + sum + "\tname\t" + sum, "name\t" + strings.Repeat("0", 32)} {
		fields := map[string]string{"_eclasses_": bad}
		if bad == "" {
			fields["INHERIT"] = "name"
		}
		if err := VerifyEclasses(fields, func(string) string { return sum }); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"A=1\nA=2", "=value", "evil", " KEY=value", "BAD=a\x00b", "BAD=x\ry", "_arise_incomplete_metadata_=true"} {
		if _, err := ParseMD5Dict(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, suffix := range []string{"", "\n"} {
		fields, err := ParseMD5Dict("X_EXTRA=a=b\n_eclasses_=_valid-1.2\t" + sum + suffix)
		if err != nil || fields["X_EXTRA"] != "a=b" {
			t.Fatalf("%v %v", fields, err)
		}
		if err := VerifyEclasses(fields, func(string) string { return sum }); err != nil {
			t.Fatal(err)
		}
	}
}
