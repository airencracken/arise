package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/docs/compatibility"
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
			// The source order must survive both ties and differences
			// smaller than one second on the same target filesystem.
			times := []time.Time{stamp.Add(-time.Second), stamp.Add(-time.Nanosecond), stamp, stamp}
			names := []string{"z", "a", "c", "b"}
			for i, name := range names {
				path := filepath.Join(image, name)
				if err := os.WriteFile(path, []byte(name), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, times[i], times[i]); err != nil {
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
			var previous time.Time
			for i, name := range names {
				fi, err := os.Stat(filepath.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				got := fi.ModTime()
				if got.Before(previous) || got.Unix() != times[i].Unix() || got.After(times[i]) ||
					(i > 0 && times[i].Equal(times[i-1]) && !previous.Equal(got)) {
					t.Errorf("mtime order for %s: got %v after %v, source %v", name, got, previous, times[i])
				}
				previous = got
			}
			tabletest.Feature(t, eapi, "mtimes preserved?", "Yes")
			if eapi == "9" {
				tabletest.Feature(t, eapi, "Rewrite symlinks?", tabletest.Yes(notices > 0))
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

// A previous pending update may contain the same bytes and still have
// different permissions or timestamps. An ordinary upgrade must use the
// next free name. Recovery retries have their own idempotency contract.
func TestPMSPendingConfiguration(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			root, image := t.TempDir(), t.TempDir()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, dir := range []string{root, image} {
				check(os.Mkdir(filepath.Join(dir, "etc"), 0755))
			}
			local, staged := filepath.Join(root, "etc/app"), filepath.Join(image, "etc/app")
			check(os.WriteFile(local, []byte("edited"), 0600))
			check(os.WriteFile(staged, []byte("default"), 0644))
			cfg := MergeConfig{Category: "cat", Package: "probe", Version: "1", RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), JournalDir: t.TempDir(), ConfigProtect: []string{"/etc"}, VDBMetadata: map[string]string{"EAPI": eapi}}
			check(Merge(t.Context(), image, cfg))
			first := filepath.Join(root, "etc/._cfg0000_app")
			if got, err := os.ReadFile(first); err != nil || string(got) != "default" {
				t.Fatalf("first update %q %v", got, err)
			}
			cfg.ReplacedVDBPath = cfg.VdbPath()
			cfg.Version = "2"
			stamp := time.Unix(1700000000, 123456789)
			check(os.Chmod(staged, 0600))
			check(os.Chtimes(staged, stamp, stamp))
			check(Merge(t.Context(), image, cfg))
			if got, err := os.ReadFile(local); err != nil || string(got) != "edited" {
				t.Fatalf("local config %q %v", got, err)
			}
			next := filepath.Join(root, "etc/._cfg0001_app")
			st, err := os.Stat(next)
			check(err)
			if st.Mode().Perm() != 0600 || !st.ModTime().Equal(stamp) {
				t.Errorf("update inherited stale metadata: %v", st)
			}
			contents, err := os.ReadFile(filepath.Join(cfg.VdbPath(), "CONTENTS"))
			check(err)
			if !strings.Contains(string(contents), "obj /etc/._cfg0001_app ") || strings.Contains(string(contents), "obj /etc/._cfg0000_app ") {
				t.Errorf("incorrect pending ownership: %s", contents)
			}
		})
	}
}

func TestPMSMergeAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct{ key, expr string }{
				{"DEPEND", "off? ( cat/lib[x]:0 )"},
				{"BDEPEND", "!cat/lib-1"},
				{"RDEPEND", "|| ( cat/other =cat/lib-1.* )"},
				{"RDEPEND", "off?( cat/lib )"},
				{"PDEPEND", "cat/lib:0/1="},
			} {
				root, image := t.TempDir(), t.TempDir()
				if err := makeDestDir(image, map[string]string{"payload": "new"}); err != nil {
					t.Fatal(err)
				}
				cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "cat", Package: "probe", Version: "1", VDBMetadata: map[string]string{"SLOT": "0", "EAPI": api, tc.key: tc.expr}}
				if err := Merge(t.Context(), image, cfg); err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Errorf("%s %q: %v", tc.key, tc.expr, err)
				}
				for _, path := range []string{cfg.VdbPath(), filepath.Join(root, "payload")} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("unexpected change to %s: %v", path, err)
					}
				}
			}
		})
	}
}
