package main

import (
	"testing"
	"time"
)

func TestCleanOptions(t *testing.T) {
	system, user := isolateHistoryConfig(t)
	writeHistoryConfig(t, system, "clean.older-than = 7d\nclean.keep = 2\n")
	writeHistoryConfig(t, user, "clean.keep = 3\n")
	o, _, err := cleanOptions([]string{"cache"})
	if err != nil || o.Apply || o.Keep != 3 || o.Age != 7*24*time.Hour {
		t.Fatalf("defaults %+v %v", o, err)
	}
	o, _, err = cleanOptions([]string{"git"})
	if err != nil || o.Apply || o.Target != "git" || len(o.Repositories) != 1 || o.Repositories[0] != *repoPath {
		t.Fatalf("git defaults %+v %v", o, err)
	}
	for _, option := range []string{"--deep", "--keep=1", "--older-than=7d"} {
		if _, _, err := cleanOptions([]string{"git", option}); err == nil {
			t.Errorf("accepted %s for git", option)
		}
	}
	for _, args := range [][]string{{"binpkgs", "--keep-versions=-1"}, {"distfiles", "--keep-versions=2"}, {"git", "--keep-versions=0"}, {"cache", "--keep-versions=1"}} {
		if _, _, err := cleanOptions(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	o, js, err := cleanOptions([]string{"cache", "--keep", "0", "--older-than", "2w", "--apply", "--json"})
	if err != nil || !js || !o.Apply || o.Keep != 0 || o.Age != 14*24*time.Hour {
		t.Fatalf("explicit %+v %v", o, err)
	}
	previous := *pretend
	t.Cleanup(func() { *pretend = previous })
	args, err := commandPretendArgs("clean", []string{"cache", "--apply", "--pretend"}, pretend)
	if err != nil {
		t.Fatal(err)
	}
	o, _, err = cleanOptions(args)
	if err != nil || o.Apply {
		t.Fatalf("pretend lost %+v %v", o, err)
	}
	for _, target := range []string{"journals", "failed-builds"} {
		o, js, err := cleanOptions([]string{target, "--json", "--apply"})
		if err != nil || !js || o.Apply || o.Target != target || o.Age != 7*24*time.Hour || target == "journals" && o.Keep != 3 {
			t.Fatal(o, err)
		}
	}
	for _, args := range [][]string{{"failed-builds", "--keep=2"}, {"journals", "--deep"}, {}, {"cache", "--keep=-1"}, {"cache", "--older-than=99999999999w"}, {"cache", "--older-than=-1h"}, {"cache", "--apply", "path"}, {"builds", "--keep=2"}, {"cache", "--older-than=1"}} {
		if _, _, err := cleanOptions(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
