// Package durablefile prepares temporary files for atomic publication.
package durablefile

import (
	"errors"
	"io"
	"os"
)

// Finish closes file even on failure. Only a nil result permits publication.
// The caller owns cleanup, rename or link, and the directory sync.
func Finish(file interface {
	io.Writer
	Chmod(os.FileMode) error
	Sync() error
	Close() error
}, data []byte, mode os.FileMode) error {
	err := file.Chmod(mode)
	if err == nil {
		var n int
		n, err = file.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}
