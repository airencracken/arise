package vdb

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/eapi"
)

// RequireKnownEAPI guards installed metadata before interpreting a package
// or running any hooks. Recognized legacy records can still be inspected.
// Phase workers apply the narrower execution policy separately.
func RequireKnownEAPI(directory string) error {
	_, err := ReadKnownEAPI(directory)
	return err
}

func ReadKnownEAPI(directory string) (string, error) {
	level, err := ReadEAPI(directory)
	if err != nil {
		return "", fmt.Errorf("read installed EAPI: %w", err)
	}
	if !eapi.Lookup(level).Known {
		return "", fmt.Errorf("%s has unsupported EAPI %q", directory, level)
	}
	return level, nil
}

// ReadEAPI reads only the identifier, before a package query or mutation.
// A missing legacy field defaults to 0. An empty or malformed field does not.
func ReadEAPI(directory string) (string, error) {
	path := filepath.Join(directory, "EAPI")
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return "0", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("invalid EAPI file %q", path)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(data), "\n"), nil
}
