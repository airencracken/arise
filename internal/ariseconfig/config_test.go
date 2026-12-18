package ariseconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayeredPreferences(t *testing.T) {
	prefix, xdg := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	user := filepath.Join(xdg, "arise/arise.conf")
	system := filepath.Join(prefix, "etc/arise/arise.conf")
	for path, data := range map[string]string{system: "a = overridden\nb = system\na = also hidden\n", user: "# local\na = user=literal # value\nother = hide\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := Load(prefix, Option{"b", "B"}, Option{"a", "A"}, Option{"c", "C"})
	if err != nil || len(rows) != 3 {
		t.Fatalf("settings: %+v, %v", rows, err)
	}
	want := []Setting{
		{Key: "b", Value: "system", Source: "system", Path: system, Line: 2},
		{Key: "a", Value: "user=literal # value", Source: "user", Path: user, Line: 2},
		{Key: "c", Value: "C", Source: "builtin"},
	}
	for i, s := range rows {
		if s != want[i] {
			t.Errorf("got %+v, want %+v", s, want[i])
		}
	}
}

func TestNoPartialPreferences(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.Mkdir(filepath.Join(dir, "arise"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "arise/arise.conf"), []byte("a = first\nb = \x1b[2J\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(t.TempDir(), Option{"a", ""}, Option{"b", ""}); err == nil || got != nil {
		t.Fatalf("partial settings: %+v, %v", got, err)
	}
}

func TestRejectConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "arise/arise.conf"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.TempDir(), Option{"a", ""}); err == nil {
		t.Fatal("accepted directory")
	}
}
