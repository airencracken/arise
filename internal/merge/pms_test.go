package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPMSMerge(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			tmp := t.TempDir()
			image, root := filepath.Join(tmp, "image"), filepath.Join(tmp, "root")
			cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "cat", Package: "pkg", Version: "1", VDBMetadata: map[string]string{"EAPI": eapi}, JournalDir: filepath.Join(tmp, "journals")}
			if err := os.MkdirAll(filepath.Join(image, "prefix/bin"), 0755); err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(1555555555, 456789000)
			const mode = 0751 | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
			for _, path := range []string{"prefix/bin", "prefix/bin/tool"} {
				src := filepath.Join(image, path)
				if path == "prefix/bin/tool" {
					if err := os.WriteFile(src, []byte("test"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chtimes(src, stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(src, mode); err != nil {
					t.Fatal(err)
				}
			}
			targets := map[string]string{
				"inside":   image + "/prefix/alias/../tool",
				"sibling":  image + "2/prefix/tool",
				"outside":  tmp + "/other/../image/prefix/tool",
				"relative": "../bin/tool",
				"trailing": image + "/prefix/bin/",
				"root":     image + "/",
			}
			for name, target := range targets {
				if err := os.Symlink(target, filepath.Join(image, name)); err != nil {
					t.Fatal(err)
				}
			}
			notices := 0
			cfg.OnNotice = func(class, message string) {
				if class == "QA" && strings.Contains(message, "Rewriting symlink") {
					notices++
				}
			}
			if err := Merge(t.Context(), image, cfg); err != nil {
				t.Fatal(err)
			}
			if eapi == "9" && notices != 0 || eapi != "9" && notices != 3 {
				t.Errorf("unexpected rewrite notices: %d", notices)
			}
			contents, err := os.ReadFile(filepath.Join(cfg.VdbPath(), "CONTENTS"))
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range targets {
				if eapi != "9" && strings.HasPrefix(want, image+"/") {
					want = want[len(image):]
				}
				got, err := os.Readlink(filepath.Join(root, name))
				if err != nil || got != want || !strings.Contains(string(contents), "sym /"+name+" -> "+want+" ") {
					t.Errorf("%s: target %q, want %q in payload and CONTENTS, error %v", name, got, want, err)
				}
			}
			for _, path := range []string{"prefix/bin", "prefix/bin/tool"} {
				st, err := os.Stat(filepath.Join(root, path))
				if err != nil {
					t.Fatal(err)
				}
				if got := st.Mode() &^ os.ModeType; got != mode {
					t.Errorf("%s: mode %s want %s", path, got, os.FileMode(mode))
				}
				if st.Mode().IsRegular() && !st.ModTime().Equal(stamp) {
					t.Errorf("mtime %v want %v", st.ModTime(), stamp)
				}
			}
		})
	}
}

func TestLiveSymlinkCollisionUsesInstalledTarget(t *testing.T) {
	image, root := t.TempDir(), t.TempDir()
	if err := os.Symlink(image+"/usr/bin/tool", filepath.Join(image, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/bin/tool", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, eapi := range []string{"7", "8", "9"} {
		err := validateLiveNewInstallTargets(image, root, nil, nil, eapi)
		if (err != nil) != (eapi == "9") {
			t.Errorf("EAPI %s: %v", eapi, err)
		}
	}
}
