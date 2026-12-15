package launchers

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/vdb"
)

func toolFixture(t *testing.T) (*os.Root, string, []vdb.Package) {
	t.Helper()
	tree, src, _ := fixture(t)
	if err := os.WriteFile(filepath.Join(src, "usr/bin/bash"), []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	pkgs := []vdb.Package{
		{Category: "app-shells", Package: "bash", Version: "5", Contents: fmt.Sprintf("obj /usr/bin/bash %x 17\n", md5.Sum([]byte(body)))},
		{Category: "app-alternatives", Package: "sh", Version: "1", Contents: "sym /usr/bin/sh -> bash 33\n"},
	}
	return tree, src, pkgs
}

func TestToolsRestoreOnlyRecordedMissingPrograms(t *testing.T) {
	tree, src, pkgs := toolFixture(t)
	get := func(digest string) (Plan, error) { return Tools(t.Context(), tree, src, pkgs, []string{"sh"}, digest) }
	p, err := get("")
	if err != nil || p.Operation != "rescue-tools" || p.Digest == "" || len(p.Actions) != 2 || p.Actions[0].Path != "/usr/bin/bash" || p.Actions[1].Target != "bash" {
		t.Fatal(p, err)
	}
	if _, err := tree.Lstat("usr/bin/bash"); !os.IsNotExist(err) {
		t.Fatal("preview wrote a file")
	}
	if _, err := get("wrong"); err == nil {
		t.Fatal("accepted wrong approval")
	}
	if done, err := get(p.Digest); err != nil || done.Restored != 2 {
		t.Fatal(done, err)
	}
	if b, err := tree.ReadFile("usr/bin/sh"); err != nil || string(b) != body {
		t.Fatal(err)
	}
	if after, err := get(""); err != nil || after.Digest != "" || len(after.Actions)+len(after.Blocked) > 0 {
		t.Fatal(after, err)
	}
	if err := tree.Remove("usr/bin/sh"); err != nil {
		t.Fatal(err)
	}
	if links, err := Tools(t.Context(), tree, "", pkgs, nil, ""); err != nil || len(links.Actions) != 1 || links.Digest == "" {
		t.Fatal(links, err)
	}
}

func TestToolsRefuseChangedSourceAndExistingDestination(t *testing.T) {
	for _, tc := range []string{"donor", "existing", "redirect", "missing"} {
		t.Run(tc, func(t *testing.T) {
			tree, src, pkgs := toolFixture(t)
			p, err := Tools(t.Context(), tree, src, pkgs, nil, "")
			if err != nil || p.Digest == "" {
				t.Fatal(p, err)
			}
			switch tc {
			case "donor":
				err = os.WriteFile(filepath.Join(src, "usr/bin/bash"), []byte("other build"), 0755)
			case "existing":
				err = tree.WriteFile("usr/bin/bash", []byte("local"), 0755)
			case "redirect":
				err = tree.Symlink("../bin/other", "usr/bin/bash")
			case "missing":
				src = ""
			}
			if err != nil {
				t.Fatal(err)
			}
			after, err := Tools(t.Context(), tree, src, pkgs, nil, p.Digest)
			if err == nil || after.Restored != 0 || after.Digest != "" {
				t.Fatal(after, err)
			}
			if _, err := tree.Lstat("usr/bin/sh"); !os.IsNotExist(err) {
				t.Fatal("partial repair")
			}
			if tc == "existing" {
				if b, err := tree.ReadFile("usr/bin/bash"); err != nil || string(b) != "local" {
					t.Fatal("overwrote existing file")
				}
			}
		})
	}
}

func TestToolsRejectAmbiguousOrUnrecognizedRecords(t *testing.T) {
	tree, src, pkgs := toolFixture(t)
	for _, name := range []string{"../bash", "/bin/bash", "ssh", "make"} {
		if _, err := Tools(t.Context(), tree, src, pkgs, []string{name}, ""); err == nil {
			t.Fatal(name)
		}
	}
	other := pkgs[0]
	other.Category = "other"
	for _, ambiguous := range [][]vdb.Package{append(slices.Clone(pkgs), other), append([]vdb.Package{other}, pkgs...)} {
		if _, err := Tools(t.Context(), tree, src, ambiguous, nil, ""); err == nil {
			t.Fatal("duplicate owner")
		}
	}
	pkgs[1].Contents = "sym /usr/bin/sh -> ../bin/bash 1\n"
	if _, err := Tools(t.Context(), tree, src, pkgs, []string{"sh"}, ""); err == nil {
		t.Fatal("nonstandard alias")
	}
}

func TestToolsMergedUsr(t *testing.T) {
	for _, link := range []string{"usr/bin", "usr/other", "/usr/bin"} {
		t.Run(link, func(t *testing.T) {
			tree, src, pkgs := toolFixture(t)
			if err := tree.Symlink(link, "bin"); err != nil {
				t.Fatal(err)
			}
			pkgs[0].Contents = fmt.Sprintf("obj /bin/bash %x 17\n", md5.Sum([]byte(body)))
			pkgs[1].Contents = "sym /bin/sh -> bash 33\n"
			p, err := Tools(t.Context(), tree, src, pkgs, []string{"sh"}, "")
			if link != "usr/bin" {
				if err == nil && p.Digest != "" {
					t.Fatalf("accepted redirected bin: %+v", p)
				}
				return
			}
			if err != nil || p.Digest == "" || len(p.Actions) != 2 || p.Actions[0].Path != "/usr/bin/bash" {
				t.Fatal(p, err)
			}
			if _, err := Tools(t.Context(), tree, src, pkgs, []string{"sh"}, p.Digest); err != nil {
				t.Fatal(err)
			}
			if got, err := tree.ReadFile("bin/sh"); err != nil || string(got) != body {
				t.Fatal(err)
			}
			pkgs[0].Contents += fmt.Sprintf("obj /usr/bin/bash %x 17\n", md5.Sum([]byte(body)))
			if _, err := Tools(t.Context(), tree, src, pkgs, nil, ""); err == nil {
				t.Fatal("accepted duplicate physical owner")
			}
		})
	}
}
