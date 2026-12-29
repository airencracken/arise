// Package upgradehistory compares observed upgrade inputs. This optional
// history never authorizes a mutation or replaces a recovery checkpoint.
package upgradehistory

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/durablefile"
)

const (
	path    = "var/lib/arise/history/last-world.json"
	maxSize = 32 << 20
)

type Fields map[string]string
type Rows map[string]Fields

// Cleanup is absent on older snapshots or when either inventory failed.
// A recorded empty list is a successful update with no new orphans.
type Cleanup struct {
	VDB     string   `json:"vdb"`
	World   string   `json:"world"`
	Orphans []string `json:"orphans"`
}

type Snapshot struct {
	Cleanup   *Cleanup  `json:"cleanup,omitempty"`
	Version   int       `json:"version"`
	At        time.Time `json:"at"`
	Policy    Rows      `json:"policy"`
	Config    Rows      `json:"config"`
	World     Rows      `json:"world"`
	Installed Rows      `json:"installed"`
	Recipes   Rows      `json:"recipes"`
	News      Rows      `json:"news"`
}

func (s Snapshot) valid() bool {
	return s.Version == 1 && !s.At.IsZero() && s.Policy != nil && s.Config != nil &&
		s.World != nil && s.Installed != nil && s.Recipes != nil && s.News != nil
}

func name(prefix string) string {
	return filepath.Join(strings.TrimPrefix(prefix, "/"), path)
}

func checkFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return errors.New("expected a private, singly linked upgrade history file")
	}
	return nil
}

// Save publishes one complete snapshot. A competing writer must never
// interleave records, and failed writes leave the previous snapshot intact.
func Save(root, prefix string, s Snapshot) error {
	if !s.valid() {
		return errors.New("incomplete upgrade history")
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > maxSize {
		return errors.New("upgrade history exceeds 32 MiB")
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	dest := name(prefix)
	if err := tree.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	dir, err := tree.OpenRoot(filepath.Dir(dest))
	if err != nil {
		return err
	}
	defer dir.Close()
	base := filepath.Base(dest)
	lock, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	if info, err := dir.Lstat(base); err == nil {
		if err := checkFile(info); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	temp := ".world-" + rand.Text()
	file, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(temp)
	if err := durablefile.Finish(file, data, 0600); err != nil {
		return err
	}
	if err := dir.Rename(temp, base); err != nil {
		return err
	}
	return lock.Sync()
}

// A nil snapshot means there is no recorded update on this installation.
func Load(root, prefix string) (*Snapshot, error) {
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	f, err := tree.OpenFile(name(prefix), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := checkFile(info); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		return nil, errors.New("upgrade history exceeds 32 MiB")
	}
	var s Snapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("invalid upgrade history: %w", err)
	}
	if dec.Decode(new(any)) != io.EOF || !s.valid() {
		return nil, errors.New("incomplete or unsupported upgrade history")
	}
	return &s, nil
}
