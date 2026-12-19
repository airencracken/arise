package oplock

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// LockRepository protects the checkout directory across an atomic .git
// replacement. Closing the handle releases the advisory lock.
func LockRepository(path string) (*os.File, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		dir.Close()
		return nil, fmt.Errorf("cannot lock repository %q for maintenance: %w", path, err)
	}
	return dir, nil
}
