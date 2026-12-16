package installedquery

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A negative result alone cannot tell us whether the unsupported package
// supplied metadata. Watch the actual files for opens, with a known control.
func TestPMSQueryReadOrder(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := t.TempDir()
			dir := filepath.Join(db, "cat/pkg-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			for key, value := range map[string]string{"SLOT": "0", "repository": "gentoo", "USE": "test", "IUSE": "test"} {
				path := filepath.Join(dir, key)
				if err := os.WriteFile(path, []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
				if _, err := unix.InotifyAddWatch(fd, path, unix.IN_OPEN); err != nil {
					t.Fatal(err)
				}
			}
			for _, level := range []string{"0" + api, api} {
				if err := os.WriteFile(filepath.Join(dir, "EAPI"), []byte(level+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
				match, err := Match(db, "cat/pkg:0::gentoo[test]", nil)
				if err != nil || match != (level == api) {
					t.Fatalf("query %q: %v %v", level, match, err)
				}
				var buf [4096]byte
				n, err := unix.Read(fd, buf[:])
				if level != api && err != unix.EAGAIN || level == api && (err != nil || n == 0) {
					t.Errorf("opens for %q: %d event bytes, %v", level, n, err)
				}
			}
		})
	}
}
