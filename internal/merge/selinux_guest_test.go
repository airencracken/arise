//go:build linux && pms_guest && pms_selinux

package merge_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/merge"
	"golang.org/x/sys/unix"
)

// Requires a disposable guest with an enforcing SELinux policy, ext4 and
// permission to assign a distinct test context to files and directories.
func TestPMSGuestLabels(t *testing.T) {
	mode, err := os.ReadFile("/sys/fs/selinux/enforce")
	want := os.Getenv("ARISE_TEST_LABEL")
	if err != nil || strings.TrimSpace(string(mode)) != "1" || want == "" {
		t.Fatal("requires an enforcing guest and ARISE_TEST_LABEL")
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			label := func(path string) string {
				t.Helper()
				buf := make([]byte, 4096)
				n, err := unix.Lgetxattr(path, "security.selinux", buf)
				check(err)
				return strings.TrimSuffix(string(buf[:n]), "\x00")
			}
			image := t.TempDir()
			check(os.Mkdir(filepath.Join(image, "shared"), 0755))
			const file = "shared/tool"
			check(os.WriteFile(filepath.Join(image, file), []byte("new"), 0755))
			for _, name := range []string{"shared", file} {
				path := filepath.Join(image, name)
				check(unix.Setxattr(path, "security.selinux", []byte(want+"\x00"), 0))
				check(unix.Setxattr(path, "user.incoming", []byte("image"), 0))
				check(os.Chmod(path, 0750|os.ModeSetgid))
			}
			// ext4 can store dates beyond the signed nanosecond range.
			stamp := time.Date(2300, 1, 1, 0, 0, 0, 123456789, time.UTC)
			ts, err := unix.TimeToTimespec(stamp)
			check(err)
			check(unix.UtimesNanoAt(unix.AT_FDCWD, filepath.Join(image, file), []unix.Timespec{ts, ts}, 0))
			source, err := os.Stat(filepath.Join(image, file))
			check(err)
			if !source.ModTime().Equal(stamp) {
				t.Fatal("guest filesystem cannot represent fixture timestamp")
			}
			for _, binary := range []bool{false, true} {
				payload := image
				if binary {
					archive := filepath.Join(t.TempDir(), "tool-1.gpkg.tar")
					check(binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{
						Path: archive, Basename: "tool-1", ImageRoot: image,
						Metadata: map[string][]byte{"CATEGORY": []byte("cat\n"), "PF": []byte("tool-1\n"), "SLOT": []byte("0\n"), "EAPI": []byte(api + "\n")},
					}))
					payload = t.TempDir()
					check(binpkg.Extract(t.Context(), archive, payload))
				}
				root := t.TempDir()
				dir := filepath.Join(root, "shared")
				check(os.Mkdir(dir, 0755))
				check(unix.Setxattr(dir, "user.local", []byte("local"), 0))
				check(unix.UtimesNanoAt(unix.AT_FDCWD, dir, []unix.Timespec{ts, ts}, 0))
				initial := label(dir)
				if initial == want {
					t.Fatal("test label must differ from default label")
				}
				cfg := merge.MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), JournalDir: t.TempDir(), Category: "cat", Package: "tool", Version: "1", VDBMetadata: map[string]string{"EAPI": api}}
				verify := func() {
					t.Helper()
					for _, name := range []string{"shared", file} {
						path := filepath.Join(root, name)
						if got := label(path); got != want {
							t.Errorf("binary=%t %s label %q want %q", binary, name, got, want)
						}
						info, err := os.Stat(path)
						check(err)
						if info.Mode()&^os.ModeType != 0750|os.ModeSetgid {
							t.Errorf("unexpected mode on %s: %s", path, info.Mode())
						}
						if !info.IsDir() && !info.ModTime().Equal(stamp) {
							t.Errorf("binary=%t mtime %v want %v", binary, info.ModTime(), stamp)
						}
					}
				}
				stop := errors.New("injected failure after relabeling")
				cfg.BeforeCommit = func() error { verify(); return stop }
				if err := merge.Merge(t.Context(), payload, cfg); !errors.Is(err, stop) {
					t.Fatalf("rollback: %v", err)
				}
				restored, err := os.Stat(dir)
				check(err)
				if !restored.ModTime().Equal(stamp) {
					t.Errorf("rollback mtime %v want %v", restored.ModTime(), stamp)
				}
				if got := label(dir); got != initial {
					t.Errorf("rollback label %q want %q", got, initial)
				}
				if _, err := unix.Getxattr(dir, "user.incoming", nil); !errors.Is(err, unix.ENODATA) {
					t.Errorf("incoming attribute survived rollback: %v", err)
				}
				if n, err := unix.Getxattr(dir, "user.local", nil); err != nil || n != 5 {
					t.Errorf("lost local attribute: %d %v", n, err)
				}
				cfg.BeforeCommit = nil
				check(merge.Merge(t.Context(), payload, cfg))
				verify()
			}
		})
	}
}
