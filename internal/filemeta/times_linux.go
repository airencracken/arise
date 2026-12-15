// Package filemeta preserves filesystem timestamps on installed payloads.
package filemeta

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// SetTimes avoids UnixNano's 1678–2262 range limit. ext4, for example,
// can store regular file mtimes through 2446. Never follow the last link.
func SetTimes(path string, atime, mtime time.Time) error {
	a, err := unix.TimeToTimespec(atime)
	if err != nil {
		return &os.PathError{Op: "atime", Path: path, Err: err}
	}
	m, err := unix.TimeToTimespec(mtime)
	if err != nil {
		return &os.PathError{Op: "mtime", Path: path, Err: err}
	}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{a, m}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return &os.PathError{Op: "utimensat", Path: path, Err: err}
	}
	return nil
}
