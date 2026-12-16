package preserved

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSLinkageEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			db := filepath.Join(root, "var/db/pkg")
			write := func(cpv, key, value string) {
				dir := filepath.Join(db, cpv)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("cat/lib-1", "EAPI", api+"\n")
			write("cat/lib-1", "NEEDED.ELF.2", "X86_64;/usr/lib/libtest.so;libtest.so;;\n")
			write("cat/app-1", "EAPI", "0"+api+"\n")
			write("cat/app-1", "CONTENTS", "obj /usr/bin/app d41d8cd98f00b204e9800998ecf8427e 1\n")
			write("cat/app-1", "NEEDED.ELF.2", "X86_64;/usr/bin/app;;;libtest.so\n")
			check := func(which string, err error) {
				if err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
					t.Errorf("%s: %v", which, err)
				}
			}
			_, err := ReverseELFConsumers(db, "cat/lib-1")
			check("consumer", err)
			_, err = ReverseELFConsumers(db, "cat/app-1")
			check("target", err)
			_, err = RevdepRebuild(root, db)
			check("revdep", err)
			_, err = FindOwningPackages(db, []string{"/usr/bin/app"})
			check("owner", err)
			_, err = vdbContentsMap(db)
			check("map", err)
			write("cat/app-1", "EAPI", api+"\n")
			if deps, err := ReverseELFConsumers(db, "cat/lib-1"); err != nil || len(deps) != 1 || deps[0] != "cat/app-1" {
				t.Fatalf("known consumer: %v %v", deps, err)
			}
		})
	}
}
