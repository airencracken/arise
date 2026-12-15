package buildusage

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/airencracken/arise/internal/durablefile"
)

const directory = "var/cache/arise/build-usage-v1"

type Sample struct {
	Package    string `json:"package"`
	Repository string `json:"repository"`
	CPV        string `json:"cpv"`
	Peak       Cost   `json:"peak"`
}

func filename(cp, repo string) string {
	return fmt.Sprintf("%s/%x.json", directory, sha256.Sum256([]byte(cp+"\x00"+repo)))
}

// Load treats all cache failures as unknown. Never wait for a FIFO or
// follow a cache file symlink. Nothing is created during planning.
func Load(root *os.Root, cp, repo string) Cost {
	name := filename(cp, repo)
	original, err := root.Lstat(name)
	if err != nil || !original.Mode().IsRegular() || original.Size() > 4096 {
		return Cost{}
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return Cost{}
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !os.SameFile(original, fi) || !fi.Mode().IsRegular() || fi.Size() > 4096 {
		return Cost{}
	}
	var s Sample
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &s) != nil || s.Package != cp || s.Repository != repo || !s.Peak.valid() {
		return Cost{}
	}
	return s.Peak
}

// Save keeps only the last successful source build per package and repository.
// Publication is atomic so concurrent previews cannot observe partial records.
func Save(rootPath string, sample Sample) error {
	if !sample.Peak.valid() || sample.Package == "" {
		return fmt.Errorf("invalid build usage sample")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, path := range []string{"var", "var/cache", "var/cache/arise", directory} {
		info, err := root.Lstat(path)
		if os.IsNotExist(err) {
			if err := root.Mkdir(path, 0755); err != nil && !os.IsExist(err) {
				return err
			}
			info, err = root.Lstat(path)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected a physical directory at /%s", path)
		}
	}
	data, err := json.Marshal(sample)
	if err != nil {
		return err
	}
	tmp := directory + "/.tmp-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if err := durablefile.Finish(f, append(data, '\n'), 0644); err != nil {
		return err
	}
	return root.Rename(tmp, filename(sample.Package, sample.Repository))
}
