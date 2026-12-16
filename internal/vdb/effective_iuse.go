package vdb

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/depstring"
)

// ReadEffectiveIUSE returns nil for older records that lack the field. An
// explicitly empty installation-time domain must stay empty on profile changes.
func ReadEffectiveIUSE(directory string) ([]string, error) {
	raw, present, err := readUseField(directory, "IUSE_EFFECTIVE")
	if err != nil || !present {
		return nil, err
	}
	return strings.Fields(raw), nil
}

// ReadLifecycleUse checks the installed record independently of the saved
// environment. An explicitly disabled flag must not inherit today's default.
func ReadLifecycleUse(directory string, implicit []string) (string, error) {
	use, present, err := readUseField(directory, "USE")
	if err != nil {
		return "", err
	}
	required, _, err := readUseField(directory, "REQUIRED_USE")
	if err != nil {
		return "", err
	}
	if required != "" {
		if !present {
			return "", fmt.Errorf("missing USE in %q, cannot verify REQUIRED_USE", directory)
		}
		iuse, _, err := readUseField(directory, "IUSE")
		if err != nil {
			return "", err
		}
		if err := depstring.CheckPackageRequiredUse(required, iuse, implicit, use); err != nil {
			return "", fmt.Errorf("%s: %w", directory, err)
		}
	}
	return use, nil
}

func readUseField(directory, name string) (string, bool, error) {
	path := filepath.Join(directory, name)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	if !fi.Mode().IsRegular() {
		return "", false, fmt.Errorf("invalid installed metadata file %q", path)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", false, err
	}
	return strings.TrimSpace(string(data)), true, nil
}

// ReadLifecycleDependency reads the installed expression without following
// redirected metadata or blocking on a FIFO. Legacy records may omit it.
func ReadLifecycleDependency(directory, field string) (string, error) {
	if field != "RDEPEND" && field != "PDEPEND" {
		return "", fmt.Errorf("invalid lifecycle dependency field %q", field)
	}
	raw, _, err := readUseField(directory, field)
	return raw, err
}
