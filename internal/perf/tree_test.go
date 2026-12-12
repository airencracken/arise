package perf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTreeWorkload(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, "metadata/md5-cache/app-test")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	add := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	add("huge-1", "KEYWORDS=amd64\nDEPEND=cat/one cat/two\nRDEPEND=cat/one\n")
	add("huge-2", "KEYWORDS=amd64\nDEPEND=cat/one cat/two cat/three\n")
	add("beta-3", "KEYWORDS=~amd64\nDEPEND=cat/one cat/two cat/three cat/four\n")
	add("beta-4", "KEYWORDS=amd64\nIUSE=+a b\n")
	add("alternates-1", "KEYWORDS=amd64\nBDEPEND=|| ( cat/b cat/c )\n")
	add("flag-1", "KEYWORDS=amd64\nREQUIRED_USE=^^ ( a b )\n")
	add("block-1", "KEYWORDS=amd64\nPDEPEND=!!cat/b !cat/c\n")
	add("bind-1", "KEYWORDS=amd64\nIDEPEND=cat/foo:=[x=] cat/z:0=\n")
	w, err := TreeWorkload(repo, "amd64", "/tmp/my arise", 1)
	if err != nil {
		t.Fatal(err)
	}
	var plans []string
	for _, c := range w.Cases {
		if c.Arise.Path != "/tmp/my arise" {
			t.Fatal(c)
		}
		if c.Normalize != "package-plan" {
			continue
		}
		for _, cmd := range []Command{c.Arise, c.Reference} {
			args := strings.Join(cmd.Args, " ")
			if !strings.Contains(args, "--pretend") || !strings.HasSuffix(args, "=app-test/"+strings.Split(c.Name, "/")[1]) {
				t.Fatal(args)
			}
		}
		plans = append(plans, c.Name)
	}
	want := []string{"dependency-names-3-app-test/huge-2", "any-of-1-app-test/alternates-1", "required-use-tokens-5-app-test/flag-1", "iuse-2-app-test/beta-4", "blockers-2-app-test/block-1", "slot-bindings-2-app-test/bind-1"}
	if !reflect.DeepEqual(plans, want) {
		t.Fatal(plans)
	}
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "load.json")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
	if loaded, err := LoadWorkload(path); err != nil || !reflect.DeepEqual(w, loaded) {
		t.Fatalf("workload round trip: %v", err)
	}
	if again, err := TreeWorkload(repo, "amd64", "/tmp/my arise", 1); err != nil || !reflect.DeepEqual(w, again) {
		t.Fatal("unstable workload")
	}
	add("huge-2", "KEYWORDS=amd64\n")
	if next, err := TreeWorkload(repo, "amd64", "arise", 1); err != nil || next.Name == w.Name {
		t.Fatal("cache change missed")
	}
	if _, err := TreeWorkload(repo, "arm64", "arise", 1); err == nil {
		t.Fatal("empty keyword set accepted")
	}
	add("bad;name-1", "KEYWORDS=amd64\n")
	if _, err := TreeWorkload(repo, "amd64", "arise", 1); err == nil {
		t.Fatal("invalid package name accepted")
	}
}

func TestSearchKeysRetainCategoriesAndExcludePortageSets(t *testing.T) {
	data := "Searching...\n* virtual/rust\n* dev-lang/rust [ Masked ]\n* rust-rebuild\n[ Applications found : 3 ]"
	if got := string(normalize([]byte(data), "search-package-keys")); got != "dev-lang/rust\nvirtual/rust" {
		t.Fatal(got)
	}
}
