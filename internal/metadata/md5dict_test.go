package metadata

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSMD5Dict(t *testing.T) {
	checkInheritedCache(t)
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

// PMS 14.3. The eclass closure comes from _eclasses_, including
// indirect inherits. A legacy key must never replace that closure.
func checkInheritedCache(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	cache := filepath.Join(dir, "entry")
	source := []byte("EAPI=9\nSLOT=0\ninherit outer\n")
	header := "EAPI=9\nSLOT=0\n_md5_=" + SourceDigest(source) + "\nINHERIT=outer\n"
	pairs := "_eclasses_="
	for _, name := range []string{"outer", "inner"} {
		data := []byte("# " + name + "\n")
		if err := os.WriteFile(filepath.Join(dir, name+".eclass"), data, 0644); err != nil {
			t.Fatal(err)
		}
		if name == "inner" {
			pairs += "\t"
		}
		pairs += name + "\t" + SourceDigest(data)
	}
	for _, tc := range []struct {
		fields string
		ok     bool
	}{
		{pairs, true},
		{"INHERITED=outer\n" + pairs, true},
		{pairs + "\nINHERITED=outer", true},
		{"INHERITED=outer", false},
		{pairs + "\nINHERITED=missing", false},
	} {
		if err := os.WriteFile(cache, []byte(header+tc.fields+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		m := PackageMetadata{EAPI: "9", INHERITED: "original"}
		ok := NewEclassDigests(dir).ReadMD5Cache(cache, source, &m)
		if ok != tc.ok || ok && m.INHERITED != "outer inner" || !ok && (m.INHERITED != "original" || m.SLOT != "") {
			t.Errorf("%q: accepted=%v inherited=%q slot=%q", tc.fields, ok, m.INHERITED, m.SLOT)
		}
	}
}
