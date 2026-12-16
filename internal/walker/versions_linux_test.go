package walker

import (
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"golang.org/x/sys/unix"
)

// Observe actual cache opens. Ignoring the result of an early read is insufficient.
func TestPMSSourceReadOrder(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			master, child := filepath.Join(root, "master"), filepath.Join(root, "child")
			writeCacheEntry(t, master, "profiles", "repo_name", "master\n")
			writeCacheEntry(t, child, "profiles", "repo_name", "child\n")
			writeCacheEntry(t, child, "metadata", "layout.conf", "masters = master\n")
			helper := "# original\n"
			writeCacheEntry(t, master, "eclass", "helper.eclass", helper)
			source := "EAPI=" + api + "\ninherit helper\nSLOT=3/4\n"
			data := "EAPI=" + api + "\nSLOT=3/4\n_eclasses_=helper\t" + metadata.SourceDigest([]byte(helper)) + "\n_md5_=" + metadata.SourceDigest([]byte(source)) + "\n"
			cache := writeCacheEntry(t, child, "metadata/md5-cache/cat", "tool-1", data)
			writeCacheEntry(t, child, "metadata/md5-cache/cat", "tool-2", data)
			fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			if _, err := unix.InotifyAddWatch(fd, cache, unix.IN_OPEN); err != nil {
				t.Fatal(err)
			}
			read := func() SourceVersion {
				t.Helper()
				r, err := NewPackageReader(child, []portage.RepoEntry{{Name: "master", Location: master}})
				if err != nil {
					t.Fatal(err)
				}
				versions, err := r.Versions("cat/tool")
				if err != nil || len(versions) != 1 || versions[0].Version != "1" {
					t.Fatalf("versions %+v: %v", versions, err)
				}
				return versions[0]
			}
			writeCacheEntry(t, child, "cat/tool", "tool-1.ebuild", "EAPI=0"+api+"\n")
			if v := read(); v.Metadata != nil || v.EAPI != "0"+api {
				t.Fatalf("unsupported source %+v", v)
			}
			buf := make([]byte, 4096)
			if n, err := unix.Read(fd, buf); err != unix.EAGAIN {
				t.Fatalf("unsupported cache read: %d bytes, %v", n, err)
			}
			writeCacheEntry(t, child, "cat/tool", "tool-1.ebuild", source)
			if v := read(); v.Metadata == nil || v.Metadata.SLOT != "3" || v.Metadata.Subslot != "4" {
				t.Fatalf("verified source %+v", v.Metadata)
			}
			if n, err := unix.Read(fd, buf); err != nil || n <= 0 {
				t.Fatalf("control cache read: %d bytes, %v", n, err)
			}
			writeCacheEntry(t, master, "eclass", "helper.eclass", "# changed\n")
			if v := read(); v.Metadata != nil {
				t.Fatalf("stale inherited metadata %+v", v.Metadata)
			}
		})
	}
}
