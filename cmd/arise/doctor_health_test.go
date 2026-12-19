package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func healthFixture(t *testing.T) healthPaths {
	t.Helper()
	root := t.TempDir()
	p := healthPaths{root, filepath.Join(root, "var/db/pkg"), filepath.Join(root, "journal"), filepath.Join(root, "resume"), filepath.Join(root, "work"), 0}
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "CONTENTS": "dir /etc\n"} {
		healthWrite(t, filepath.Join(p.db, "cat/pkg-1", name), body)
	}
	return p
}

func healthWrite(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHealthPriorityAndSharedFindings(t *testing.T) {
	p := healthFixture(t)
	healthWrite(t, filepath.Join(p.journals, "old/state.json"), `{"version":2,"root":"/","live_root":true,"status":"committed"}`)
	r, err := diagnoseHealth(t.Context(), p)
	if err != nil || r.Status != "clear" || r.Records != 1 || !r.DependenciesChecked || r.WorkFree == nil || r.Next != "" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := os.Stat(p.work); !os.IsNotExist(err) {
		t.Fatal("created work directory")
	}
	healthWrite(t, filepath.Join(p.root, "etc/._cfg0000_example"), "incoming")
	healthWrite(t, filepath.Join(p.root, "etc/._cfg0001_example"), "newer")
	healthWrite(t, filepath.Join(p.db, "cat/pkg-1/RDEPEND"), "${RDEPEND}")
	healthWrite(t, filepath.Join(p.root, "var/cache/edb/mtimedb"), `{"resume":{"myopts":{"secret":"private"},"mergelist":[["ebuild","/","cat/pkg-1","merge"]]}}`)
	healthWrite(t, p.resume, `{"packages":[{"atom":"cat/pkg-1","completed":false}]}`)
	healthWrite(t, filepath.Join(p.journals, "new/state.json"), `{"version":2,"root":"/","live_root":true,"status":"active"}`)
	r, err = diagnoseHealth(t.Context(), p)
	if err != nil || r.Next != "arise recover status" || r.Status != "attention" || r.DependenciesChecked || len(r.Findings) != 6 {
		t.Fatalf("%+v %v", r, err)
	}
	if r.Findings[0].Area != "journal" || r.Findings[1].Area != "checkpoint" {
		t.Errorf("recovery checks should come first: %+v", r.Findings)
	}
	if text := r.text(false); !strings.Contains(text, "Let any running") || !strings.Contains(text, "skipped") || strings.Contains(text, "0001") || !strings.Contains(r.text(true), "0001") {
		t.Fatal(text)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(string(data), "private") || !strings.Contains(string(data), `"records_read":1`) {
		t.Fatal(string(data), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := diagnoseHealth(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestHealthCheckpointAndHostileState(t *testing.T) {
	p := healthFixture(t)
	healthWrite(t, p.resume, `{"packages":[{"atom":"cat/pkg-1","finalizing":true}]}`)
	r, err := diagnoseHealth(t.Context(), p)
	if err != nil || r.Next != "arise recover status" || len(r.Findings) != 1 {
		t.Fatal(r, err)
	}
	outside := t.TempDir()
	healthWrite(t, filepath.Join(outside, "state.json"), "private")
	if err := os.Symlink(outside, p.journals); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p.resume); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(p.resume, 0600); err != nil {
		t.Fatal(err)
	}
	r, err = diagnoseHealth(t.Context(), p)
	if err != nil || len(r.Findings) != 2 || strings.Contains(r.text(true), "private") {
		t.Fatal(r, err)
	}
}
