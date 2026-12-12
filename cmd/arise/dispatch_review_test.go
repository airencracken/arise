package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDispatchRecoveryCLI(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	t.Setenv("EROOT", root)
	for name, data := range map[string]string{
		"etc/portage/make.conf":  "CONFIG_PROTECT=\"/etc\"\n",
		"etc/dispatch-conf.conf": "archive-dir=/archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n",
		"etc/test.conf":          "value=current\n", "archive/etc/test.conf.1": "value=earlier\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	*pretend = true
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"--history", "/etc/test.conf"}, 0, "test.conf.1"},
		{[]string{"--restore", "/etc/test.conf", "1"}, 0, "+value=earlier"},
		{[]string{"--restore", "/etc/test.conf", "10"}, 2, ""},
		{[]string{"--restore"}, 2, ""},
	} {
		out, code := captureInfoOutput(t, func() int { return runDispatchConf(tc.args) })
		if code != tc.code || !strings.Contains(out, tc.want) {
			t.Fatalf("dispatch-conf %v: exit %d %s", tc.args, code, out)
		}
	}
	if data, err := os.ReadFile(filepath.Join(root, "etc/test.conf")); err != nil || string(data) != "value=current\n" {
		t.Fatalf("preview changed config %q %v", data, err)
	}
}
