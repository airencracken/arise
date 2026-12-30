//go:build tui

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/oplock"
)

// The reviewed file is a new fragment. Never follow a package.use symlink,
// replace a user's file, or approve the resulting package plan implicitly.
func (r *pendingReview) publishUse(ctx context.Context) error {
	if !allowPendingWrites() || r.stage != useStage || len(r.use) == 0 {
		return fmt.Errorf("USE writes disabled")
	}
	lock, err := oplock.TryAcquireVDB(*vdbDir, commandBuildRoots().PhaseDependencies()...)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := checkActiveJournals(commandEnv("ROOT", "/")); err != nil {
		return err
	}
	state, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, r.sources)
	if err != nil {
		return err
	}
	if state != r.digest {
		return fmt.Errorf("state changed since review")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return publishUseFragment(r.file, strings.Join(r.use.lines(), "\n")+"\n")
}

func publishUseFragment(path, data string) error {
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("requires an existing package.use directory. Keep your current configuration and review the rules manually")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	opened, err := d.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return fmt.Errorf("package.use changed while opening")
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.Name() >= filepath.Base(path) {
			return fmt.Errorf("cannot put this rule after %q without changing existing priority", e.Name())
		}
	}
	tmp := ".arise-use-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.WriteString(data)
	if err == nil {
		err = f.Chmod(0644)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := root.Link(tmp, filepath.Base(path)); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return fmt.Errorf("published %s but directory sync failed: %w", path, err)
	}
	return nil
}
