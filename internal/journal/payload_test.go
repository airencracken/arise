package journal

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPackageCopiesStayIndependentAndProtected(t *testing.T) {
	for _, finish := range []string{"rollback", "interrupted", "state replaced", "success"} {
		t.Run(finish, func(t *testing.T) {
			root := t.TempDir()
			j, err := Begin(t.TempDir(), root)
			if err != nil {
				t.Fatal(err)
			}
			file := root + "/app"
			old := bytes.Repeat([]byte{'a'}, 1<<20)
			if err := os.WriteFile(file, old, 0600); err != nil {
				t.Fatal(err)
			}
			if err := j.Capture(file); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := j.ReleasePackagePayload(); err == nil {
				t.Fatal("released active journal")
			}
			backup := filepath.Join(j.Dir(), "backups/00000000")
			if b, err := os.ReadFile(backup); err != nil || !bytes.Equal(b, old) {
				t.Fatal("not an independent copy", err)
			}
			if finish == "rollback" {
				if err := j.Rollback(); err != nil {
					t.Fatal(err)
				}
				if b, err := os.ReadFile(file); err != nil || !bytes.Equal(b, old) {
					t.Fatal(err)
				}
				return
			}
			if err := j.CommitPackage(); err != nil {
				t.Fatal(err)
			}
			again, err := Open(j.Dir())
			if err != nil {
				t.Fatal(err)
			}
			if p, err := again.InspectPayload(t.Context(), time.Now().Add(time.Hour)); err != nil || p.Files != 0 {
				t.Fatal("unconfirmed finalization", p, err)
			}
			if err := again.ReleasePackagePayload(); err == nil {
				t.Fatal("reopened journal authorized finalization")
			}
			switch finish {
			case "state replaced":
				if err := os.Rename(j.Dir()+"/state.json", j.Dir()+"/previous"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(j.Dir()+"/state.json", []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := j.ReleasePackagePayload(); err == nil {
					t.Fatal("released changed operation")
				}
			case "success":
				if err := j.ReleasePackagePayload(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(backup); os.IsNotExist(err) != (finish == "success") {
				t.Fatal(err)
			}
		})
	}
}
