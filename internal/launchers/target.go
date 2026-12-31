package launchers

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// DirectoryID distinguishes a new installation mounted at an old path.
// A read-only to read-write remount keeps this identity. Older kernels
// without mount IDs still supply device and inode numbers.
type DirectoryID struct {
	Path   string `json:"path"`
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	Mount  uint64 `json:"mount_id,omitempty"`
}

func directoryID(tree *os.Root, path string) (DirectoryID, error) {
	dir, err := tree.OpenFile(filepath.Clean(strings.TrimPrefix(path, "/")), unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return DirectoryID{}, err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return DirectoryID{}, err
	}
	id := DirectoryID{Path: path, Device: uint64(st.Dev), Inode: st.Ino}
	var x unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &x); err == nil {
		if x.Mask&unix.STATX_MNT_ID != 0 {
			id.Mount = x.Mnt_id
		}
	} else if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) {
		return DirectoryID{}, fmt.Errorf("identify target directory %q: %w", path, err)
	}
	return id, nil
}

// Include separate filesystems such as /usr even if the root did not change.
// Walk actions in plan order to keep the approval digest reproducible.
func targetDirectories(tree *os.Root, actions []Action) ([]DirectoryID, error) {
	paths := []string{"/"}
	seen := map[string]bool{"/": true}
	for _, action := range actions {
		dir := filepath.Dir(action.Path)
		if !seen[dir] {
			seen[dir] = true
			paths = append(paths, dir)
		}
	}
	ids := make([]DirectoryID, 0, len(paths))
	for _, path := range paths {
		id, err := directoryID(tree, path)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}
