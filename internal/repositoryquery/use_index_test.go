package repositoryquery

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestPMSBinaryUseIndex(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "pkg-1.gpkg.tar")
			if err := os.WriteFile(path, []byte("index fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			info := &binpkg.BinPkgInfo{Category: "cat", Package: "pkg", Version: "1", Slot: "0", EAPI: api}
			meta := map[string][]byte{"IUSE": []byte("+a b c"), "USE": {}, "REQUIRED_USE": []byte("^^ (\n ( a? ( b ) ) c\n)")}
			base, err := binpkg.NewPackageIndexEntry(path, dir, info, meta)
			if err != nil {
				t.Fatal(err)
			}
			if base["REQUIRED_USE"] != "^^ ( ( a? ( b ) ) c )" {
				t.Errorf("lost multiline assertion: %v", base)
			}
			delete(meta, "USE")
			info.Version = "5"
			meta["REQUIRED_USE"] = []byte("!a")
			missing, err := binpkg.NewPackageIndexEntry(path, dir, info, meta)
			if err != nil {
				t.Fatal(err)
			}
			idx := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
				base,
				{"CPV": "cat/pkg-2", "PATH": "2", "EAPI": api, "USE": "c", "IUSE": "a b c", "REQUIRED_USE": "^^ ( ( a? ( b ) ) c )"},
				{"CPV": "cat/pkg-3", "PATH": "3", "EAPI": api, "USE": "c", "IUSE": "a b", "REQUIRED_USE": "c"},
				{"CPV": "cat/pkg-4", "PATH": "4", "EAPI": api, "USE": "-a", "IUSE": "b", "REQUIRED_USE": "!a"},
				missing,
				{"CPV": "cat/pkg-6", "PATH": "6", "EAPI": api, "USE": "c", "REQUIRED_USE": "c"},
				{"CPV": "cat/pkg-7", "PATH": "7", "EAPI": api, "USE": "c", "IUSE": "++c", "REQUIRED_USE": "c"},
			}}
			data, err := idx.Encode(time.Unix(1, 0))
			if err != nil {
				t.Fatal(err)
			}
			got, err := binpkg.ParsePackagesIndex(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if use, ok := got.Packages[0]["USE"]; !ok || use != "" {
				t.Error("lost explicit empty USE")
			}
			for i, entry := range got.Packages {
				query := "=" + entry["CPV"]
				best, err := BestBinary(got, nil, query)
				if err != nil || (best != nil) != (i == 0) {
					t.Errorf("%s visibility: %v %v", query, best, err)
				}
				raw, err := BestBinaryMetadata(got, nil, query)
				if err != nil || raw == nil {
					t.Errorf("%s diagnostic: %v %v", query, raw, err)
				}
			}
			if best, err := BestBinary(got, nil, "cat/pkg"); err != nil || best["CPV"] != "cat/pkg-1" {
				t.Errorf("fallback: %v %v", best, err)
			}
			got.Packages[2]["IUSE_EFFECTIVE"] = "a b c"
			got.Packages[2]["USE"] = "-a +c"
			if best, err := BestBinary(got, nil, "cat/pkg[c]"); err != nil || best["CPV"] != "cat/pkg-3" {
				t.Errorf("implicit: %v %v", best, err)
			}
		})
	}
}
