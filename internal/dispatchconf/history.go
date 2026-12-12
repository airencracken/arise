package dispatchconf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Archive slots contain local versions. The separate .dist files are the
// original vendor inputs to three-way merges and must survive a restore.
func historyPaths(opts Options, name string) (string, string, error) {
	root, err := cleanRoot(opts.Root)
	if err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(name) || filepath.Clean(name) != name || name == "/" {
		return "", "", fmt.Errorf("expected an absolute configuration path within ROOT")
	}
	current := rooted(root, name)
	protected := false
	for _, dir := range opts.Protect {
		if pathWithin(rooted(root, dir), current) {
			protected = true
			break
		}
	}
	if !protected || isMasked(root, current, opts.Mask) || pathWithin(opts.ArchiveDir, current) || candidateName.MatchString(filepath.Base(current)) {
		return "", "", fmt.Errorf("%q is outside the protected configuration selection", name)
	}
	path, err := backupPath(root, current, opts.ArchiveDir)
	if err != nil {
		return "", "", err
	}
	for _, parent := range []string{filepath.Dir(path), filepath.Dir(current)} {
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return "", "", err
		}
		if resolved != parent {
			return "", "", fmt.Errorf("refusing symlink in configuration or archive path %q", parent)
		}
	}
	return current, path, nil
}

func archiveSlot(path string, slot int) string {
	if slot == 0 {
		return path
	}
	return path + "." + strconv.Itoa(slot)
}

// SavedVersion describes an archive slot without exposing file contents.
type SavedVersion struct {
	Slot       int       `json:"slot"`
	Path       string    `json:"path"`
	Modified   time.Time `json:"modified"`
	Bytes      int64     `json:"bytes"`
	ManualOnly bool      `json:"manual_only"`
}

// Versions lists local backups newest first. Ignore vendor merge inputs.
func Versions(opts Options, name string) ([]SavedVersion, error) {
	opts = normalize(opts)
	_, base, err := historyPaths(opts, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	versions := make([]SavedVersion, 0, 10)
	for slot := 0; slot <= 9; slot++ {
		path := archiveSlot(base, slot)
		st, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		versions = append(versions, SavedVersion{slot, path, st.ModTime(), st.Size(), !st.Mode().IsRegular()})
	}
	return versions, nil
}

// History lists newest first, without reading or printing configuration values.
func History(opts Options, name string) error {
	opts = normalize(opts)
	versions, err := Versions(opts, name)
	if err != nil {
		return err
	}
	if versions != nil {
		fmt.Fprintf(opts.Output, "Saved local versions of %q (0 is newest)\n", name)
	}
	for _, v := range versions {
		kind := ""
		if v.ManualOnly {
			kind = "  (manual recovery only)"
		}
		fmt.Fprintf(opts.Output, "  %d  %s  %d bytes  %q%s\n", v.Slot, v.Modified.Format(time.RFC3339), v.Bytes, v.Path, kind)
	}
	if len(versions) == 0 {
		fmt.Fprintln(opts.Output, "No saved versions found.")
	}
	return nil
}

type restoreInputs struct {
	current, base, source string
	local, saved          string
}

func loadRestore(opts Options, name string, slot int) (r restoreInputs, err error) {
	if slot < 0 || slot > 9 {
		return r, errors.New("expected a version number from 0 to 9")
	}
	r.current, r.base, err = historyPaths(opts, name)
	if err != nil {
		return r, err
	}
	r.source = archiveSlot(r.base, slot)
	r.local, err = reviewText(r.current)
	if err != nil {
		return r, err
	}
	r.saved, err = reviewText(r.source)
	return r, err
}

// RestoreChanged validates both files without running a viewer or hooks.
func RestoreChanged(opts Options, name string, slot int) (bool, error) {
	r, err := loadRestore(normalize(opts), name, slot)
	return err == nil && r.local != r.saved, err
}

// Restore displays the selected content before requesting confirmation.
// Keep the live file's permissions, and archive it before atomic replacement.
func Restore(ctx context.Context, opts Options, name string, slot int, preview bool) (resultErr error) {
	opts = normalize(opts)
	r, err := loadRestore(opts, name, slot)
	if err != nil {
		return err
	}
	current, base, source := r.current, r.base, r.source
	local, saved := r.local, r.saved
	if local == saved {
		fmt.Fprintln(opts.Output, "The selected version already matches the current file.")
		return nil
	}
	fmt.Fprintf(opts.Output, "Reviewing version %d of %q from %q\n", slot, name, source)
	// Use the normal noninteractive diff on private copies. A configured
	// interactive viewer must never be passed writable live restore inputs.
	dir, err := os.MkdirTemp("", "arise-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	left, right := filepath.Join(dir, "current"), filepath.Join(dir, "saved")
	if err := os.WriteFile(left, []byte(local), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(right, []byte(saved), 0600); err != nil {
		return err
	}
	// Previewing a mounted system must not execute its configured commands.
	if preview {
		opts.DiffCommand = "diff -u --label current --label saved -- %s %s"
	}
	if err := showDiff(ctx, opts, left, right); err != nil {
		return err
	}
	if preview {
		fmt.Fprintln(opts.Output, "Preview only. The current and archived files are unchanged.")
		return nil
	}
	fmt.Fprintf(opts.Output, "Save the current file to %q and restore version %d? Type restore to proceed > ", base, slot)
	answer, err := bufio.NewReader(opts.Input).ReadString('\n')
	if err != nil || strings.TrimSpace(answer) != "restore" {
		fmt.Fprintln(opts.Output, "Cancelled. No files changed.")
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := runHooks(ctx, opts.HookDir, "pre-session"); err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, runHooks(context.WithoutCancel(ctx), opts.HookDir, "post-session"))
	}()
	stage, err := os.MkdirTemp(filepath.Dir(current), ".arise-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "restored")
	validate := func() error {
		if _, _, err := historyPaths(opts, name); err != nil {
			return err
		}
		if err := (draft{local: local, incoming: saved}).unchanged(Candidate{Current: current, New: source}); err != nil {
			return err
		}
		if err := atomicWriteFrom(current, next, []byte(saved)); err != nil {
			return err
		}
		return saveCurrent(current, base)
	}
	if err := replaceChecked(ctx, next, Candidate{Current: current}, opts, validate); err != nil {
		return err
	}
	fmt.Fprintf(opts.Output, "Restored %q. The previous contents are saved at %q.\n", name, base)
	return nil
}
