package durablefile

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
)

type faultyFile struct {
	bytes.Buffer
	syncErr, closeErr error
	closed            bool
}

func (f *faultyFile) Chmod(os.FileMode) error { return nil }
func (f *faultyFile) Sync() error             { return f.syncErr }
func (f *faultyFile) Close() error            { f.closed = true; return f.closeErr }

func TestFinishRequiresSyncAndClose(t *testing.T) {
	for _, f := range []*faultyFile{
		{syncErr: io.ErrUnexpectedEOF}, {closeErr: os.ErrClosed},
		{syncErr: io.ErrUnexpectedEOF, closeErr: os.ErrClosed},
	} {
		err := Finish(f, []byte("data"), 0600)
		if err == nil || !f.closed || f.String() != "data" ||
			f.syncErr != nil && !errors.Is(err, f.syncErr) ||
			f.closeErr != nil && !errors.Is(err, f.closeErr) {
			t.Fatalf("file=%+v err=%v", f, err)
		}
	}
}
