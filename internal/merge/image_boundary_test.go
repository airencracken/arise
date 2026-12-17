package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func imageFixture(t *testing.T, api string) (MergeConfig, string) {
	t.Helper()
	root, image := t.TempDir(), t.TempDir()
	cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "cat", Package: "example", Version: "1", JournalDir: t.TempDir(), VDBMetadata: map[string]string{"EAPI": api}}
	if err := makeDestDir(image, map[string]string{"usr/share/app/data": "installed"}); err != nil {
		t.Fatal(err)
	}
	return cfg, image
}

// PMS 13.2.2 and 13.6 constrain ebuilds. These cases pin Arise's policy
// for nonconforming images and the normal package lifetime alongside it.
func TestPMSImageBoundary(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				cfg, image := imageFixture(t, api)
				for _, name := range []string{"empty", "state"} {
					if err := os.MkdirAll(filepath.Join(image, "var/lib", name), 0755); err != nil {
						t.Fatal(err)
					}
				}
				if err := Merge(t.Context(), image, cfg); err != nil {
					t.Fatal(err)
				}
				state := filepath.Join(cfg.RootDir, "var/lib/state/local")
				if err := os.WriteFile(state, []byte("local"), 0600); err != nil {
					t.Fatal(err)
				}
				empty := filepath.Join(cfg.RootDir, "var/lib/empty")
				if st, err := os.Stat(empty); err != nil || !st.IsDir() {
					t.Fatalf("empty directory missing after merge: %v", err)
				}
				if err := UnmergeAt(t.Context(), cfg.RootDir, cfg.VdbDir, cfg.vdbPath(), cfg.JournalDir); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{empty, filepath.Join(cfg.RootDir, "usr/share/app/data"), cfg.vdbPath()} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Errorf("not removed %q: %v", path, err)
					}
				}
				if got, err := os.ReadFile(state); err != nil || string(got) != "local" {
					t.Errorf("local state %q: %v", got, err)
				}
			})
			for _, mode := range []string{"fifo", "socket", "prefix"} {
				t.Run(mode, func(t *testing.T) {
					cfg, image := imageFixture(t, api)
					if mode == "prefix" {
						cfg, image = prefixMergeFixture(t)
						cfg.VDBMetadata["EAPI"] = api
					}
					path := filepath.Join(image, cfg.EPrefix, "z-invalid")
					if mode == "socket" {
						fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
						if err != nil {
							t.Fatal(err)
						}
						defer syscall.Close(fd)
						// A package build can already exceed sun_path before the
						// fixture name is appended. Bind relative to the image.
						t.Chdir(filepath.Dir(path))
						if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: filepath.Base(path)}); err != nil {
							t.Fatal(err)
						}
					} else if err := syscall.Mkfifo(path, 0600); err != nil {
						t.Fatal(err)
					}
					// A named pipe must never reach an open for reading.
					if _, err := CheckCollisions(image, cfg.VdbDir, nil); err == nil || !strings.Contains(err.Error(), "z-invalid") {
						t.Fatalf("preflight accepted special file: %v", err)
					}
					cfg.OnStage = func(stage string) {
						if stage == "merge" {
							t.Fatal("mutation began before type check")
						}
					}
					if err := Merge(t.Context(), image, cfg); err == nil || !strings.Contains(err.Error(), "z-invalid") {
						t.Fatalf("merge accepted special file: %v", err)
					}
					for _, rel := range []string{"usr/share/app/data", "etc/probe", "z-invalid", "var/db/pkg/" + cfg.Category + "/" + cfg.Package + "-1"} {
						if _, err := os.Lstat(filepath.Join(cfg.RootDir, cfg.EPrefix, rel)); !os.IsNotExist(err) {
							t.Errorf("unexpected mutation %s: %v", rel, err)
						}
					}
				})
			}
		})
	}
}

func TestSharedRemoval(t *testing.T) {
	for _, action := range []string{"uninstall", "upgrade", "reinstall"} {
		t.Run(action, func(t *testing.T) {
			for _, mode := range []string{"directory", "alias", "reverse", "distinct", "final-link", "rollback"} {
				t.Run(mode, func(t *testing.T) {
					cfg, image := imageFixture(t, "9")
					root := cfg.RootDir
					check := func(err error) {
						t.Helper()
						if err != nil {
							t.Fatal(err)
						}
					}
					check(Merge(t.Context(), image, cfg))
					check(os.Symlink("usr/share", filepath.Join(root, "share")))
					record := filepath.Join(cfg.vdbPath(), "CONTENTS")
					payload, err := os.ReadFile(record)
					check(err)
					peer := "dir /usr/share/app\n"
					keepFile, keepDirectory := false, true
					switch mode {
					case "alias", "rollback":
						peer = strings.ReplaceAll(string(payload), "/usr/share/", "/share/")
						keepFile = true
					case "reverse":
						peer = string(payload)
						check(os.WriteFile(record, []byte(strings.ReplaceAll(peer, "/usr/share/", "/share/")), 0644))
						keepFile = true
					case "distinct":
						peer = "dir /other/app\nobj /other/app/data 0123456789abcdef0123456789abcdef 1\n"
						keepDirectory = false
					case "final-link":
						check(os.Symlink("usr/share/app/data", filepath.Join(root, "link")))
						peer = "sym /link -> usr/share/app/data 1\n"
						keepDirectory = false
					}
					check(makeDestDir(cfg.VdbDir, map[string]string{"cat/peer-1/CONTENTS": peer}))
					stop := errors.New("rollback")
					var hook func() error
					if mode == "rollback" {
						hook = func() error { return stop }
					}
					old := cfg.vdbPath()
					if action == "uninstall" {
						err = UnmergeWithConfig(t.Context(), UnmergeConfig{RootDir: root, VDBDir: cfg.VdbDir, PackagePath: old, JournalDir: cfg.JournalDir, BeforeCommit: hook})
					} else {
						next := t.TempDir()
						check(makeDestDir(next, map[string]string{"opt/new": "new"}))
						cfg.ReplacedVDBPath = old
						if action == "upgrade" {
							cfg.Version = "2"
						}
						cfg.BeforeCommit = hook
						err = Merge(t.Context(), next, cfg)
					}
					if mode == "rollback" {
						if !errors.Is(err, stop) {
							t.Fatalf("rollback: %v", err)
						}
						if got, err := os.ReadFile(record); err != nil || string(got) != string(payload) {
							t.Fatalf("lost package record: %v", err)
						}
					} else {
						check(err)
					}
					for rel, want := range map[string]bool{"usr/share/app/data": keepFile, "usr/share/app": keepDirectory, "share": true} {
						_, err := os.Lstat(filepath.Join(root, rel))
						if want && err != nil || !want && !os.IsNotExist(err) {
							t.Errorf("%s: want retained=%t: %v", rel, want, err)
						}
					}
				})
			}
		})
	}
}

func TestOwnedDirectoryCollision(t *testing.T) {
	for _, mode := range []string{"file", "link", "shared"} {
		t.Run(mode, func(t *testing.T) {
			cfg, image := imageFixture(t, "9")
			dest := filepath.Join(cfg.RootDir, "var/state")
			if err := os.MkdirAll(dest, 0755); err != nil {
				t.Fatal(err)
			}
			if err := makeDestDir(cfg.VdbDir, map[string]string{"cat/peer-1/CONTENTS": "dir /var/state\n"}); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(image, "var"), 0755); err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(image, "var/state")
			var err error
			switch mode {
			case "file":
				err = os.WriteFile(stage, []byte("new"), 0644)
			case "link":
				err = os.Symlink("new", stage)
			case "shared":
				err = os.Mkdir(stage, 0755)
			}
			if err != nil {
				t.Fatal(err)
			}
			err = Merge(t.Context(), image, cfg)
			if mode == "shared" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "cat/peer") {
				t.Fatalf("expected ownership conflict: %v", err)
			}
			if info, err := os.Lstat(dest); err != nil || !info.IsDir() {
				t.Fatalf("lost shared directory: %v", err)
			}
		})
	}
}

func TestPreservedCleanup(t *testing.T) {
	for _, mode := range []string{"prefix", "alias", "malformed", "unreadable", "required", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			cfg, image := prefixMergeFixture(t)
			if mode == "alias" {
				cfg, image = imageFixture(t, "8")
			}
			check(Merge(t.Context(), image, cfg))
			root := cfg.effectiveRoot()
			path := cfg.EPrefix + "/usr/lib/libold.so.1"
			entry := "obj " + path + " 0123456789abcdef0123456789abcdef 1\n"
			kept := "dir " + cfg.EPrefix + "/usr/lib\n"
			registry := "{\"cat/provider:0\":[\"cat/provider-1\",1,[\"" + path + "\"]]}\n"
			check(makeDestDir(root, map[string]string{"usr/lib/libold.so.1": "old", "var/db/pkg/cat/provider-1/CONTENTS": kept + entry, "var/db/pkg/cat/peer-1/CONTENTS": "", "var/lib/portage/preserved_libs_registry": registry}))
			needed := filepath.Join(cfg.VdbDir, "cat/peer-1/NEEDED.ELF.2")
			stop := errors.New("before commit")
			u := UnmergeConfig{RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: cfg.vdbPath(), JournalDir: cfg.JournalDir}
			switch mode {
			case "alias":
				check(os.Symlink("usr/lib", filepath.Join(root, "lib")))
				check(os.WriteFile(filepath.Join(cfg.VdbDir, "cat/peer-1/CONTENTS"), []byte(strings.Replace(entry, "/usr/lib/", "/lib/", 1)), 0644))
			case "malformed":
				check(os.WriteFile(needed, []byte("broken\n"), 0644))
			case "unreadable":
				check(os.Mkdir(needed, 0755))
			case "required":
				check(os.WriteFile(needed, []byte("X86_64;/usr/bin/app;;;libold.so.1;x86_64\n"), 0644))
			case "rollback":
				u.BeforeCommit = func() error { return stop }
			}
			err := UnmergeWithConfig(t.Context(), u)
			switch mode {
			case "malformed", "unreadable":
				if err == nil || !strings.Contains(err.Error(), "NEEDED.ELF.2") {
					t.Errorf("expected dependency error: %v", err)
				}
			case "rollback":
				if !errors.Is(err, stop) {
					t.Fatal(err)
				}
			default:
				check(err)
			}
			want := kept + entry
			if mode == "prefix" {
				want = kept
			}
			if data, err := os.ReadFile(filepath.Join(cfg.VdbDir, "cat/provider-1/CONTENTS")); err != nil || string(data) != want {
				t.Errorf("provider CONTENTS=%q, want %q (%v)", data, want, err)
			}
			data, err := os.ReadFile(filepath.Join(root, "usr/lib/libold.so.1"))
			if mode == "prefix" {
				if !os.IsNotExist(err) {
					t.Errorf("obsolete payload: %v", err)
				}
			} else if err != nil || string(data) != "old" {
				t.Errorf("lost library: %q %v", data, err)
			}
			if mode == "rollback" || mode == "malformed" || mode == "unreadable" {
				if _, err := os.Stat(cfg.vdbPath()); err != nil {
					t.Errorf("lost original VDB: %v", err)
				}
				if data, err := os.ReadFile(filepath.Join(root, "var/lib/portage/preserved_libs_registry")); err != nil || string(data) != registry {
					t.Errorf("lost registry: %q %v", data, err)
				}
			}
		})
	}
}

func TestPMSHardlink(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cfg, image := imageFixture(t, api)
			src := filepath.Join(image, "usr/share/app/data")
			if err := os.Link(src, filepath.Join(image, "other")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(src, 0751); err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(1600000000, 123400000)
			if err := os.Chtimes(src, stamp, stamp); err != nil {
				t.Fatal(err)
			}
			if err := Merge(t.Context(), image, cfg); err != nil {
				t.Fatal(err)
			}
			first := filepath.Join(cfg.RootDir, "other")
			want, err := md5File(src)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(src)
			if err != nil {
				t.Fatal(err)
			}
			for _, code := range []syscall.Errno{syscall.EXDEV, syscall.EMLINK, syscall.EOPNOTSUPP, syscall.EACCES} {
				dst := filepath.Join(t.TempDir(), "copy")
				link := func(old, new string) error { return &os.LinkError{Op: "link", Old: old, New: new, Err: code} }
				sum, err := installLinkedFile(link, first, want, src, dst, info, cfg.Builder)
				if code == syscall.EACCES {
					if !errors.Is(err, code) {
						t.Fatalf("lost link error: %v", err)
					}
					if _, err := os.Lstat(dst); !os.IsNotExist(err) {
						t.Fatalf("unexpected copy after link error: %v", err)
					}
					continue
				}
				if err != nil || sum != want {
					t.Fatalf("fallback %v: %s, %v", code, sum, err)
				}
				for _, path := range []string{first, filepath.Join(cfg.RootDir, "usr/share/app/data"), dst} {
					st, err := os.Stat(path)
					if err != nil || !st.ModTime().Equal(stamp) || st.Mode().Perm() != 0751 {
						t.Fatalf("metadata for %q: %v %v", path, st, err)
					}
					if data, err := os.ReadFile(path); err != nil || string(data) != "installed" {
						t.Fatalf("file %q: %q %v", path, data, err)
					}
				}
			}
		})
	}
}

func TestRemovalMetadata(t *testing.T) {
	for _, mode := range []string{"fifo", "symlink", "legacy", "malformed", "needed-fifo", "needed-symlink"} {
		t.Run(mode, func(t *testing.T) {
			cfg, image := imageFixture(t, "8")
			if err := Merge(t.Context(), image, cfg); err != nil {
				t.Fatal(err)
			}
			if mode == "legacy" || mode == "malformed" || strings.HasPrefix(mode, "needed-") {
				path := filepath.Join(cfg.vdbPath(), "NEEDED.ELF.2")
				var err error
				switch mode {
				case "legacy":
					err = os.WriteFile(path, []byte("X86_64;/usr/lib/test;libexample.so;;liba.so,libb.so\n"), 0644)
				case "malformed":
					err = os.WriteFile(path, []byte("broken"), 0644)
				case "needed-fifo":
					err = syscall.Mkfifo(path, 0600)
				case "needed-symlink":
					err = os.Symlink("CONTENTS", path)
				}
				if err != nil {
					t.Fatal(err)
				}
				provided, pErr := neededProviders(path)
				needed, nErr := installedNeeds(cfg.VdbDir)
				if mode == "legacy" {
					if pErr != nil || nErr != nil || provided["libexample.so"] != "/usr/lib/test" || !needed["liba.so"] || !needed["libb.so"] {
						t.Fatalf("unexpected legacy dependencies: %v %v %v %v", provided, needed, pErr, nErr)
					}
				} else if pErr == nil || nErr == nil {
					t.Fatalf("accepted damaged ELF metadata: %v %v", pErr, nErr)
				}
				return
			}
			path := filepath.Join(cfg.vdbPath(), "CONTENTS")
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			var err error
			if mode == "fifo" {
				err = syscall.Mkfifo(path, 0600)
			} else {
				err = os.Symlink("CONTENTS.saved", path)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := UnmergeAt(t.Context(), cfg.RootDir, cfg.VdbDir, cfg.vdbPath(), cfg.JournalDir); err == nil || !strings.Contains(err.Error(), "CONTENTS") {
				t.Fatalf("expected invalid inventory: %v", err)
			}
			if data, err := os.ReadFile(filepath.Join(cfg.RootDir, "usr/share/app/data")); err != nil || string(data) != "installed" {
				t.Fatalf("payload lost %q: %v", data, err)
			}
		})
	}
}
