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

// History lists newest first, without reading or printing configuration values.
func History(opts Options, name string) error {
	opts = normalize(opts)
	_, base, err := historyPaths(opts, name)
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(opts.Output, "No saved versions found.")
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(opts.Output, "Saved local versions of %q (0 is newest)\n", name)
	count := 0
	for slot := 0; slot <= 9; slot++ {
		path := archiveSlot(base, slot)
		st, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		kind := ""
		if !st.Mode().IsRegular() {
			kind = "  (manual recovery only)"
		}
		fmt.Fprintf(opts.Output, "  %d  %s  %d bytes  %q%s\n", slot, st.ModTime().Format(time.RFC3339), st.Size(), path, kind)
		count++
	}
	if count == 0 {
		fmt.Fprintln(opts.Output, "No saved versions found.")
	}
	return nil
}

// Restore displays the selected content before requesting confirmation.
// Keep the live file's permissions, and archive it before atomic replacement.
func Restore(ctx context.Context, opts Options, name string, slot int, preview bool) (resultErr error) {
	opts = normalize(opts)
	if slot < 0 || slot > 9 {
		return errors.New("expected a version number from 0 to 9")
	}
	current, base, err := historyPaths(opts, name)
	if err != nil {
		return err
	}
	source := archiveSlot(base, slot)
	local, err := reviewText(current)
	if err != nil {
		return err
	}
	saved, err := reviewText(source)
	if err != nil {
		return err
	}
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
