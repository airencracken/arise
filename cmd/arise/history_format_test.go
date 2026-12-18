package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryFormat(t *testing.T) {
	log := historyTestLog(t)
	for _, tc := range []struct {
		mode, format, filter, want string
	}{
		{"list", "compact", "firefox", "2023-11-14 22:15:00  merge  2m 00s  www-client/firefox-121::gentoo\n"},
		{"list", `<date> <kind> <atom>\n  <duration> (<seconds>s)`, "firefox", "2023-11-14 22:15:00 merge www-client/firefox-121::gentoo\n  2 minutes (120s)\n"},
		{"list", `<start>\t<end>\t<cpv>\t<compact>\n`, "firefox", "2023-11-14 22:15:00\t2023-11-14 22:17:00\twww-client/firefox-121\t2m 00s\n"},
		{"list", `<<<kind>> <seconds> <seconds> 100% \\ $(echo nope)`, "old", "<unmerge> 5 5 100% \\ $(echo nope)\n"},
		{"incomplete", "<status>|<end>|<duration>|<seconds>|<repo>", "unfinished", "incomplete||unknown||\n"},
		{"list", "<package>", "missing", ""},
		{"stats", "<package>::<repo> <kind> <root> <runs> <samples> <incomplete> <median> <average> <p90> <total>", "firefox", "www-client/firefox::gentoo merge / 2 2 0 1m 30s 1m 30s 2m 00s 3m 00s\n"},
		{"stats", "<incomplete>|<samples>|<median>|<total>", "unfinished", "1|0|unknown|unknown\n"},
	} {
		var out, stderr bytes.Buffer
		args := []string{tc.mode, "--log", log, "--utc", "--limit", "1", "--format", tc.format, tc.filter}
		code := runHistoryWithWriters(t.Context(), args, &out, &stderr, time.Now())
		if code != 0 || out.String() != tc.want || stderr.Len() != 0 {
			t.Errorf("%v: exit %d, got %q, want %q, stderr %q", args, code, out.String(), tc.want, stderr.String())
		}
	}
}

func TestHistoryFormatErrorsBeforeReading(t *testing.T) {
	for _, args := range [][]string{
		{"--format", ""}, {"--format", "<bad>"}, {"--format", "<cpv"}, {"--format", "<runs>"},
		{"stats", "--format", "compact"}, {"stats", "--format", "<duration>"}, {"--json", "--format", "<kind>"}, {"--json", "--format", "default"},
	} {
		var out, stderr bytes.Buffer
		code := runHistoryWithWriters(t.Context(), append(args, "--log", t.TempDir()+"/absent"), &out, &stderr, time.Now())
		if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), "--format") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out.String(), stderr.String())
		}
	}
}

func TestHistoryFormatTreatsLogFieldsAsData(t *testing.T) {
	log := filepath.Join(t.TempDir(), "emerge.log")
	data := "100: >>> emerge (1 of 1) cat/pkg-1::test to /alt/<seconds>\\n\x1b[31m\n"
	if err := os.WriteFile(log, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ format, want string }{
		{"<root>|<atom>|<status>", "/alt/<seconds>\\n?[31m|cat/pkg-1::test|incomplete\n"},
		{"compact", "1970-01-01 00:01:40  merge  unknown  cat/pkg-1::test  [root /alt/<seconds>\\n?[31m]  [incomplete]\n"},
	} {
		var out, stderr bytes.Buffer
		args := []string{"incomplete", "--log", log, "--utc", "--format", tc.format}
		if code := runHistoryWithWriters(t.Context(), args, &out, &stderr, time.Now()); code != 0 || out.String() != tc.want {
			t.Fatalf("exit %d, got %q, want %q, stderr %q", code, out.String(), tc.want, stderr.String())
		}
	}
}
