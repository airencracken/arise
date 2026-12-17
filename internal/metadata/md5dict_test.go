package metadata

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSMD5Dict(t *testing.T) {
	// Independent RFC 1321 vectors. A cache produced and checked with
	// the same incorrect digest implementation would otherwise pass.
	for input, want := range map[string]string{
		"":               "d41d8cd98f00b204e9800998ecf8427e",
		"abc":            "900150983cd24fb0d6963f7d28e17f72",
		"message digest": "f96b697d7cb7938d525a2f31aaf161d0",
	} {
		if got := SourceDigest([]byte(input)); got != want {
			t.Errorf("digest of %q = %q, want %q", input, got, want)
		}
	}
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

func TestPMSCacheInheritance(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			const pairs = "_eclasses_=outer\tabc\tinner\tdef\n"
			const legacy = "INHERITED=outer\n"
			source := "EAPI=" + api + "\nSLOT=0\n"
			for _, suffix := range []string{pairs + legacy, legacy + pairs, legacy + "_eclasses_=outer\tabc\n\tinner\tdef\n"} {
				m, err := ParseCacheEntry("cat/pkg-1", []byte(source+suffix))
				if err != nil || m.INHERITED != "outer inner" || m.Unknown["INHERITED"] != "outer" {
					t.Errorf("incomplete closure or lost raw metadata for %q: %+v %v", suffix, m, err)
				}
			}
			if _, err := ParseCacheEntry("cat/pkg-1", []byte(source+legacy+"_eclasses_=outer\tabc\tinner\n")); err == nil {
				t.Fatal("accepted truncated closure")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "entry")
			if err := os.WriteFile(path, []byte(source+"_md5_="+SourceDigest([]byte(source))+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			m := PackageMetadata{EAPI: api, INHERITED: "stale"}
			if !NewEclassDigests(dir).ReadMD5Cache(path, []byte(source), &m) || m.INHERITED != "" {
				t.Errorf("empty closure: %+v", m)
			}
		})
	}
}

func TestPMSHomepageCache(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "entry")
			source := []byte("EAPI=" + api + "\nSLOT=0\n")
			for _, tc := range []struct {
				value string
				valid bool
			}{
				{"https://one.invalid/ https://two.invalid/", true},
				{"implicit? ( https://one.invalid/ )", api != "9"},
				{"( )", false}, {"https://one.invalid/ -> new", false},
			} {
				entry := string(source) + "HOMEPAGE=" + tc.value + "\n_md5_=" + SourceDigest(source) + "\n"
				if err := os.WriteFile(path, []byte(entry), 0644); err != nil {
					t.Fatal(err)
				}
				m := PackageMetadata{EAPI: api, HOMEPAGE: "original"}
				ok := NewEclassDigests(dir).ReadMD5Cache(path, source, &m)
				if ok != tc.valid || ok && m.HOMEPAGE != tc.value || !ok && (m.HOMEPAGE != "original" || m.SLOT != "") {
					t.Errorf("%q: accepted=%t, homepage=%q slot=%q", tc.value, ok, m.HOMEPAGE, m.SLOT)
				}
			}
		})
	}
}
