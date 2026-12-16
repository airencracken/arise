package eprefix

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseRedirects(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	const offset = "/opt/test prefix"
	db := filepath.Join(root, offset, "var/db/pkg")
	if err := CheckDatabase(root, offset, db); err != nil {
		t.Fatal(err)
	}
	if err := CheckDatabase(alias, offset, filepath.Join(alias, offset, "var/db/pkg")); err == nil {
		t.Error("accepted redirected mounted root")
	}
	if err := os.MkdirAll(filepath.Join(root, offset), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../var", filepath.Join(root, offset, "var")); err != nil {
		t.Fatal(err)
	}
	if err := CheckDatabase(root, offset, db); err == nil {
		t.Error("accepted redirected Prefix state")
	}
}
