//go:build linux && pms_guest

package merge_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/imagepolicy"
	"github.com/airencracken/arise/internal/merge"
)

// Run only in a disposable root-capable Linux guest. The owner of either
// component may be explicit, unrelated to the userpriv build account.
func TestPMSGuestOwnership(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Fatal("requires root in a disposable guest")
	}
	builder, err := imagepolicy.PortageBuilder()
	if err != nil {
		t.Fatal(err)
	}
	if builder.UID == 0 || builder.GID == 0 {
		t.Fatal("expected unprivileged builder")
	}
	const mode = 0750 | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
	type owner struct{ uid, gid int }
	service := owner{builder.UID + 1, builder.GID + 1}
	stamp := time.Unix(1567891234, 123456789)
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			image := t.TempDir()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(os.Mkdir(filepath.Join(image, "dir"), 0755))
			for name, who := range map[string]owner{"dir": {builder.UID, builder.GID}, "dir/uid": {builder.UID, service.gid}, "dir/gid": {service.uid, builder.GID}, "dir/service": service} {
				path := filepath.Join(image, name)
				if name != "dir" {
					check(os.WriteFile(path, []byte("hello"), 0600))
				}
				check(os.Chown(path, who.uid, who.gid))
				check(os.Chmod(path, mode))
				check(os.Chtimes(path, stamp, stamp))
			}
			for _, binary := range []bool{false, true} {
				root := t.TempDir()
				cfg := merge.MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "cat", Package: "probe", Version: "1", VDBMetadata: map[string]string{"EAPI": eapi}, JournalDir: t.TempDir()}
				payload := image
				if binary {
					path := filepath.Join(t.TempDir(), "probe-1.gpkg.tar")
					check(binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{
						Builder: builder, Path: path, Basename: "probe-1", ImageRoot: image,
						Metadata: map[string][]byte{"CATEGORY": []byte("cat\n"), "PF": []byte("probe-1\n"), "SLOT": []byte("0\n"), "EAPI": []byte(eapi + "\n")},
					}))
					payload = t.TempDir()
					check(binpkg.Extract(t.Context(), path, payload))
				} else {
					cfg.Builder = builder
				}
				check(merge.Merge(t.Context(), payload, cfg))
				for name, want := range map[string]owner{"dir": {0, 0}, "dir/uid": {0, service.gid}, "dir/gid": {service.uid, 0}, "dir/service": service} {
					st, err := os.Stat(filepath.Join(root, name))
					check(err)
					stat := st.Sys().(*syscall.Stat_t)
					if int(stat.Uid) != want.uid || int(stat.Gid) != want.gid || st.Mode()&^os.ModeType != mode || !st.IsDir() && !st.ModTime().Equal(stamp) {
						t.Errorf("binary=%t %s got %d:%d mode=%s mtime=%v want %d:%d with all special bits and preserved file mtime", binary, name, stat.Uid, stat.Gid, st.Mode(), st.ModTime(), want.uid, want.gid)
					}
				}
			}
		})
	}
}
