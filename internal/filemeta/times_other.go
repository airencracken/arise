//go:build !linux

package filemeta

import (
	"os"
	"time"
)

func SetTimes(path string, atime, mtime time.Time) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	return os.Chtimes(path, atime, mtime)
}
