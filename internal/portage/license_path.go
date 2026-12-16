package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/airencracken/arise/internal/depstring"
)

// LicensePath searches RepositoryLookupDirectories in order. Only absence
// permits fallback. A broken override must not silently change the terms.
func LicensePath(directories []string, name string) (string, error) {
	if !depstring.ValidLicenseName(name) {
		return "", fmt.Errorf("invalid license name %q", name)
	}
	for _, directory := range directories {
		path := filepath.Join(directory, "licenses", name)
		found, err := checkLicenseEntry(directory, name)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if found {
			return path, nil
		}
	}
	return "", fmt.Errorf("no file for %q in the repository or its masters", name)
}

func checkLicenseEntry(directory, name string) (bool, error) {
	repo, err := os.OpenRoot(directory)
	if err != nil {
		return false, err
	}
	defer repo.Close()
	if _, err := repo.Lstat("licenses"); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if dir, err := repo.Stat("licenses"); err != nil {
		return false, err
	} else if !dir.IsDir() {
		return false, fmt.Errorf("licenses is not a directory")
	}
	entry := filepath.Join("licenses", name)
	if _, err := repo.Lstat(entry); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	info, err := repo.Stat(entry)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("expected a regular license file")
	}
	// Do not block if a FIFO replaces the file between stat and open.
	file, err := repo.OpenFile(entry, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, opened) {
		return false, fmt.Errorf("license file changed during lookup")
	}
	var first [1]byte
	if _, err := file.Read(first[:]); err != nil {
		return false, fmt.Errorf("empty or unreadable license file: %w", err)
	}
	return true, nil
}
