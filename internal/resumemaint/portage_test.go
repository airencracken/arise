package resumemaint

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortageQueues(t *testing.T) {
	base := t.TempDir()
	tree, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	if r, err := InspectPortage(tree); err != nil || len(r.Active) > 0 {
		t.Fatal(r, err)
	}
	dir := filepath.Join(base, "var/cache/edb")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "mtimedb")
	for _, data := range []string{"not JSON", "null", `{"resume":{}}`, `{"resume":{"mergelist":[["binary","/","../bad","merge"]]}}`, `{"resume_backup":{"mergelist":[[]]}}`} {
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectPortage(tree); err == nil {
			t.Errorf("accepted %s", data)
		}
	}
	good := `{"resume":{"myopts":{"secret":"private"},"mergelist":[["ebuild","/","cat/pkg-1","merge"],["binary","/old/","cat/pkg-2","merge"]]},"resume_backup":{"mergelist":[["installed","/","cat/old-1","uninstall"]]}}`
	if err := os.WriteFile(p, []byte(good), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := InspectPortage(tree)
	if err != nil || len(r.Active) != 2 || r.Active[1].Root != "/old/" || len(r.Backup) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), "private") {
		t.Fatal("emitted unrelated options")
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != good {
		t.Fatal("modified Portage state")
	}
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(p+".old", p); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectPortage(tree); err == nil {
		t.Fatal("followed absolute link")
	}
}
