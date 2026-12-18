package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func isolateHistoryConfig(t *testing.T) (system, user string) {
	t.Helper()
	prefix, xdg := t.TempDir(), t.TempDir()
	t.Setenv("EPREFIX", prefix)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("ROOT", "/")
	return filepath.Join(prefix, "etc/arise/arise.conf"), filepath.Join(xdg, "arise/arise.conf")
}

func writeHistoryConfig(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func historyOutput(t *testing.T, args ...string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	if rc := runHistoryWithWriters(t.Context(), args, &out, &stderr, time.Now()); rc != 0 || stderr.Len() > 0 {
		t.Fatalf("%q: exit %d, stderr %q", args, rc, &stderr)
	}
	return out.String()
}

func TestHistoryFormatPreferences(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	log := historyTestLog(t)
	writeHistoryConfig(t, system, "history.format = compact\nhistory.stats.format = <package>: <median>\n")
	if got := historyOutput(t, "--log", log, "--utc", "--limit", "1", "firefox"); got != "2023-11-14 22:15:00  merge  2m 00s  www-client/firefox-121::gentoo\n" {
		t.Errorf("system default: %q", got)
	}
	writeHistoryConfig(t, user, `# My display defaults
history.format = <cpv>\t<seconds> #1
history.incomplete.format = <status> <cpv>
`)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "--log", log, "--limit", "1", "firefox"}, "www-client/firefox-121\t120 #1\n"},
		{[]string{"stats", "--log", log, "firefox"}, "www-client/firefox: 1m 30s\n"},
		{[]string{"incomplete", "--log", log}, "incomplete cat/unfinished-1\n"},
		{[]string{"--log", log, "--format", "<duration>", "old"}, "5 seconds\n"},
	} {
		if got := historyOutput(t, tc.args...); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.args, got, tc.want)
		}
	}
	writeHistoryConfig(t, user, "history.format = default\n")
	if got := historyOutput(t, "--log", log, "old"); !strings.Contains(got, "unmerge time: 5 seconds") {
		t.Fatalf("user reset: %q", got)
	}
}

func TestHistoryFormatConfigErrorsAndOverrides(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	log := historyTestLog(t)
	writeHistoryConfig(t, system, "history.format = <bad>\n")
	writeHistoryConfig(t, user, "history.format = <seconds>\n")
	if got := historyOutput(t, "--log", log, "old"); got != "5\n" {
		t.Fatalf("shadowed invalid pattern: %q", got)
	}
	for _, bad := range []string{"history.format = <bad>", "history.format = ", "history.format = \x1b[2J<atom>", "history.format compact"} {
		writeHistoryConfig(t, user, "# Heading\n"+bad+"\n")
		var out, stderr bytes.Buffer
		if rc := runHistoryWithWriters(t.Context(), []string{"--log", log}, &out, &stderr, time.Now()); rc != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), user+":2") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", bad, rc, &out, &stderr)
		}
	}
	if got := historyOutput(t, "--json", "--log", log); !json.Valid([]byte(got)) {
		t.Fatalf("JSON: %q", got)
	}
	if got := historyOutput(t, "--format", "default", "--log", log); !strings.Contains(got, "Package history") {
		t.Fatalf("built-in default: %q", got)
	}
	if got := historyOutput(t, "--format", "<seconds>", "--log", log, "old"); got != "5\n" {
		t.Fatalf("explicit format: %q", got)
	}
}

func TestHistoryFormatHomeFallback(t *testing.T) {
	isolateHistoryConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	writeHistoryConfig(t, filepath.Join(home, ".config/arise/arise.conf"), "history.format = $HOME=<seconds> $(echo nope)\n")
	if got := historyOutput(t, "--log", historyTestLog(t), "old"); got != "$HOME=5 $(echo nope)\n" {
		t.Fatalf("literal home default: %q", got)
	}
}

func TestHistoryConfigBoundaries(t *testing.T) {
	_, user := isolateHistoryConfig(t)
	writeHistoryConfig(t, user, "history.format = compact\nhistory.format = default\n")
	if _, err := configuredHistoryFormat("list"); err == nil || !strings.Contains(err.Error(), user+":2: duplicate") {
		t.Fatalf("duplicate: %v", err)
	}
	writeHistoryConfig(t, user, strings.Repeat("#", (64<<10)+1))
	if _, err := configuredHistoryFormat("list"); err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("oversized: %v", err)
	}
	if _, _, err := readHistoryPreference(filepath.Dir(user), "history.format"); err == nil {
		t.Fatal("accepted directory")
	}
}

func TestHistoryConfigIgnoresMountedRoot(t *testing.T) {
	system, _ := isolateHistoryConfig(t)
	root := t.TempDir()
	t.Setenv("ROOT", root)
	writeHistoryConfig(t, system, "history.format = host=<cpv>")
	writeHistoryConfig(t, filepath.Join(root, system), "history.format = target=<cpv>")
	if got := historyOutput(t, "--log", historyTestLog(t), "old"); got != "host=cat/old-1\n" {
		t.Fatalf("unexpected preference from ROOT: %q", got)
	}
}
