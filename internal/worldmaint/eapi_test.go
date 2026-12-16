package worldmaint

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

func TestPMSWorldEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			repo, world, vdbRoot := filepath.Join(root, "repo"), filepath.Join(root, "world"), filepath.Join(root, "vdb")
			writeFixture(t, filepath.Join(repo, "profiles/repo_name"), "test\n")
			writeFixture(t, world, "cat/only\ncat/mixed\n=cat/slot-2:3::test\ncat/uncached\ncat/badcache\ncat/normal\ncat/stale\ncat/masked\n")
			for _, name := range []string{"only", "mixed", "slot", "uncached", "badcache", "normal", "stale", "masked"} {
				writeInstalled(t, vdbRoot, "cat/"+name+"-2", "3", "test")
			}
			add := func(pkg, ver, level, cache, keywords string) {
				name := pkg + "-" + ver
				source := "# probe\nEAPI=" + level + "\nSLOT=3\n"
				writeFixture(t, filepath.Join(repo, "cat", pkg, name+".ebuild"), source)
				if cache != "" {
					sum := metadata.SourceDigest([]byte(source))
					if pkg == "stale" {
						sum = metadata.SourceDigest([]byte("obsolete"))
					}
					writeFixture(t, filepath.Join(repo, "metadata/md5-cache/cat", name), "EAPI="+cache+"\nSLOT=3\nKEYWORDS="+keywords+"\n_md5_="+sum+"\n")
				}
			}
			add("only", "2", "future", api, "-amd64")
			add("mixed", "1", api, api, "amd64")
			add("mixed", "2", "future", "future", "amd64")
			add("slot", "1", api, api, "amd64")
			add("slot", "2", "0"+api, api, "-amd64")
			add("uncached", "2", "unknown", "", "")
			add("badcache", "2", api, "future", "-amd64")
			add("normal", "2", api, api, "amd64")
			add("stale", "2", api, api, "-amd64")
			add("masked", "2", api, api, "-amd64")
			add("masked", "3", "future", api, "amd64")
			cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64", "ACCEPT_KEYWORDS": "amd64"}}
			got, err := Check(world, vdbRoot, repo, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Actions) != 0 {
				t.Errorf("unsafe repairs: %+v", got.Actions)
			}
			var deferred []string
			for _, issue := range got.Issues {
				if issue.Kind != "unverified" {
					t.Errorf("expected uncertainty, got %+v", issue)
				}
				deferred = append(deferred, issue.Entry)
			}
			want := []string{"=cat/slot-2:3::test", "cat/badcache", "cat/masked", "cat/only", "cat/stale", "cat/uncached"}
			if !reflect.DeepEqual(deferred, want) {
				t.Errorf("deferred %v want %v", deferred, want)
			}
		})
	}
}

func BenchmarkWorldSelection(b *testing.B) {
	root := b.TempDir()
	repo, world, vdbRoot := filepath.Join(root, "repo"), filepath.Join(root, "world"), filepath.Join(root, "vdb")
	write := func(path, body string) {
		b.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			b.Fatal(err)
		}
	}
	write(world, "cat/pkg0\n")
	write(filepath.Join(vdbRoot, "cat/pkg0-1/SLOT"), "0\n")
	write(filepath.Join(vdbRoot, "cat/pkg0-1/EAPI"), "8\n")
	write(filepath.Join(vdbRoot, "cat/pkg0-1/CONTENTS"), "obj /file 0 0\n")
	write(filepath.Join(vdbRoot, "cat/pkg0-1/repository"), "repo\n")
	source := "EAPI=8\nSLOT=0\n"
	for i := range 1000 {
		name := fmt.Sprintf("pkg%d", i)
		write(filepath.Join(repo, "cat", name, name+"-1.ebuild"), source)
		write(filepath.Join(repo, "metadata/md5-cache/cat", name+"-1"), source+"_md5_="+metadata.SourceDigest([]byte(source))+"\n")
	}
	b.ReportAllocs()
	for b.Loop() {
		report, err := Check(world, vdbRoot, repo, nil)
		if err != nil || len(report.Issues) != 0 {
			b.Fatalf("%+v %v", report, err)
		}
	}
}

func TestWorldSubslot(t *testing.T) {
	root := t.TempDir()
	repo, world, db := filepath.Join(root, "repo"), filepath.Join(root, "world"), filepath.Join(root, "vdb")
	writeFixture(t, filepath.Join(repo, "profiles/repo_name"), "test\n")
	writeFixture(t, world, "=cat/tool-2:3/4::test\n=cat/tool-3:3/4::test\n")
	writeInstalled(t, db, "cat/tool-2", "3/4", "test")
	writeCache(t, repo, "cat/tool-2", "3/4")
	writeFixture(t, filepath.Join(repo, "cat/tool/tool-4.ebuild"), "EAPI=future\n")
	report, err := Check(world, db, repo, nil)
	if err != nil || len(report.Issues) != 1 || report.Issues[0].Entry != "=cat/tool-3:3/4::test" || report.Issues[0].Kind != Unavailable {
		t.Fatalf("subslot selection %+v: %v", report, err)
	}
}
