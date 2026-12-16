package packagequery

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/dgraph-io/badger/v4"
)

func TestPMSOfflineEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"owner", "list", "which", "exact", "iuse"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				const cp = "cat/a-b"
				known := cp + "-1"
				for i, level := range []string{api, "10", "0" + api, "paludis-test", strings.Repeat("x", 70000)} {
					suffix := string(rune('1' + i))
					createTestFile(t, filepath.Join(dir, cp+"-"+suffix, "EAPI"), level+"\n")
					createTestFile(t, filepath.Join(dir, cp+"-"+suffix, "CONTENTS"), "obj /usr/bin/tool abc 1\n")
					createTestFile(t, filepath.Join(dir, cp, "a-b-"+suffix+".ebuild"), "# "+strings.Repeat("x", 70000)+"\n\n EAPI='"+level+"'\n")
				}
				switch mode {
				case "owner":
					rows, err := Owners(dir, []string{"/usr/bin/tool"})
					if err != nil || len(rows) != 1 || rows[0].Package != known {
						t.Fatalf("owners %v %v", rows, err)
					}
				case "list":
					rows, err := List(dir, "")
					if err != nil || len(rows) != 1 || rows[0] != known {
						t.Fatalf("list %v %v", rows, err)
					}
				case "which":
					path, err := Which(dir, cp)
					if err != nil || filepath.Base(path) != "a-b-1.ebuild" {
						t.Fatalf("selected %q %v", path, err)
					}
				case "exact":
					if path, err := Which(dir, "="+cp+"-2"); err == nil || path != "" {
						t.Fatalf("selected unknown version %q", path)
					}
				case "iuse":
					db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					entries := make(chan *metadata.PackageMetadata, 1)
					entries <- &metadata.PackageMetadata{Category: "cat", Package: "a-b", Version: "1", EAPI: "10", IUSE: "forbidden"}
					close(entries)
					if _, err := ingest.Ingest(db, entries); err != nil {
						t.Fatal(err)
					}
					if iuse, _, err := Uses(db, dir, known); err != nil || iuse != "" {
						t.Fatalf("IUSE %q %v", iuse, err)
					}
				}
			})
		}
	}
}
