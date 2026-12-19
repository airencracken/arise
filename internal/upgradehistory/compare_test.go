package upgradehistory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func sample() Snapshot {
	return Snapshot{
		Version: 1, At: time.Now().UTC(), World: Rows{"app/foo": {}},
		Config:    Rows{"make.conf": {"fingerprint": "old-secret-digest"}},
		Policy:    Rows{"profile": {"path": "desktop"}},
		Installed: Rows{"app/foo-1": {"slot": "0/1", "USE": "ssl", "dependencies": "old-private"}},
		Recipes:   Rows{"app/foo-1::gentoo": {"masked": "false", "KEYWORDS": "amd64"}},
		News:      Rows{"2026-12-10-foo": {"title": "Read me", "revision": "1"}},
	}
}

func TestComparison(t *testing.T) {
	a, b := sample(), sample()
	if r := Compare(a, b); r.Baseline == nil || r.Changes == nil || len(r.Changes) != 0 || r.Next != "" {
		t.Fatal(r)
	}
	b.Config["make.conf"]["fingerprint"] = "new-private"
	b.Policy["profile"]["path"] = "desktop/systemd"
	b.Installed["app/foo-1"]["slot"] = "0/2"
	b.Installed["app/foo-1"]["dependencies"] = "new-private"
	b.Recipes["app/foo-1::gentoo"]["masked"] = "true"
	b.World["app/baz"] = Fields{}
	b.News["2026-12-10-foo"]["revision"] = "2"
	r := Compare(a, b)
	if len(r.Changes) != 7 || r.Changes[3].Field != "dependencies" || r.Changes[4].Field != "slot" || r.Changes[4].Before != "0/1" || r.Changes[4].After != "0/2" || r.Changes[5].Field != "masked" || r.Changes[6].Field != "revision" {
		t.Fatalf("%+v", r)
	}
	data, err := json.Marshal(r)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "secret") {
		t.Fatal(string(data), err)
	}
	for range 10 {
		again, err := json.Marshal(Compare(a, b))
		if err != nil || string(again) != string(data) {
			t.Fatal(string(again), err)
		}
	}
}

func TestPublication(t *testing.T) {
	root := t.TempDir()
	const prefix = "/opt/gentoo"
	if s, err := Load(root, prefix); s != nil || err != nil {
		t.Fatal(s, err)
	}
	if _, err := os.Stat(filepath.Join(root, "opt")); !os.IsNotExist(err) {
		t.Fatal("read created state")
	}
	a := sample()
	if err := Save(root, prefix, a); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, prefix, path)
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if s, err := Load(root, ""); err != nil || s != nil {
		t.Fatal("crossed Prefix", s, err)
	}
	if err := Save(root, prefix, Snapshot{}); err == nil {
		t.Fatal("accepted incomplete snapshot")
	}
	if s, err := Load(root, prefix); err != nil || !s.At.Equal(a.At) {
		t.Fatal(s, err)
	}
	if err := os.WriteFile(file, []byte("{} trailing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, prefix); err == nil {
		t.Fatal("accepted damaged data")
	}
	if err := Save(root, prefix, sample()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, prefix); err == nil {
		t.Fatal("accepted public data")
	}
}

func TestUnsafeDestinations(t *testing.T) {
	for _, kind := range []string{"fifo", "symlink", "parent", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			out := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(out, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, path)
			if kind != "parent" {
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			switch kind {
			case "fifo":
				err = syscall.Mkfifo(file, 0600)
			case "symlink":
				err = os.Symlink(out, file)
			case "parent":
				err = os.Symlink(filepath.Dir(out), filepath.Join(root, "var"))
			case "hardlink":
				err = os.Link(out, file)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Load(root, ""); err == nil {
				t.Fatal("unsafe read")
			}
			if err := Save(root, "", sample()); err == nil {
				t.Fatal("unsafe publication")
			}
			if data, err := os.ReadFile(out); err != nil || string(data) != "keep" {
				t.Fatal(string(data), err)
			}
		})
	}
}
