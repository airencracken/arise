package dispatchconf

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unicode"
	"unicode/utf8"

	shlex "github.com/anmitsu/go-shlex"
)

const maxReviewBytes = 2 << 20

func reviewText(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("review requires regular files")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxReviewBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxReviewBytes || !utf8.Valid(raw) {
		return "", errors.New("review requires UTF-8 text up to 2 MiB")
	}
	text := string(raw)
	for _, r := range text {
		if !unicode.IsPrint(r) && r != '\t' && r != '\r' && r != '\n' {
			return "", errors.New("unsupported control character in configuration")
		}
	}
	return text, nil
}

type draft struct {
	path, local, incoming string
}

func (d draft) cleanup() {
	if d.path != "" {
		_ = os.RemoveAll(filepath.Dir(d.path))
	}
}

func (d draft) unchanged(c Candidate) error {
	for _, input := range []struct{ path, want string }{{c.Current, d.local}, {c.New, d.incoming}} {
		text, err := reviewText(input.path)
		if err != nil {
			return err
		}
		if text != input.want {
			return fmt.Errorf("%q changed during review. Restart dispatch-conf", input.path)
		}
	}
	return nil
}

// Use private copies so a visual editor cannot accidentally save over
// either original. Copy only the left-hand result back to the draft.
func visualMerge(ctx context.Context, opts Options, left, right string) (string, error) {
	dir, err := os.MkdirTemp("", "arise-review-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	local, incoming := filepath.Join(dir, "local"), filepath.Join(dir, "incoming")
	if err := os.WriteFile(local, []byte(left), 0600); err != nil {
		return "", err
	}
	if err := os.WriteFile(incoming, []byte(right), 0400); err != nil {
		return "", err
	}
	parts, err := shlex.Split(opts.MergeEditor, true)
	if err != nil || len(parts) == 0 {
		return "", errors.New("invalid merge editor")
	}
	cmd := exec.CommandContext(ctx, parts[0], append(parts[1:], local, incoming)...)
	if input, ok := opts.Input.(*os.File); ok {
		cmd.Stdin = input
	}
	cmd.Stdout, cmd.Stderr = opts.Output, opts.Error
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("merge editor: %w", err)
	}
	return reviewText(local)
}

func (d *draft) stage(ctx context.Context, opts Options, c Candidate, reader *bufio.Reader, choice byte, selected string) (string, bool, error) {
	local, err := reviewText(c.Current)
	if err != nil {
		return "", false, err
	}
	incoming, err := reviewText(c.New)
	if err != nil {
		return "", false, err
	}
	var output, notice string
	left := local
	if selected == d.path {
		if err := d.unchanged(c); err != nil {
			return "", false, err
		}
		left, err = reviewText(d.path)
		if err != nil {
			return "", false, err
		}
	}
	if choice == 'v' {
		output, err = visualMerge(ctx, opts, left, incoming)
		if err != nil {
			return "", false, err
		}
		if output == left {
			return "Editor closed without changes.", false, nil
		}
		notice = "Review the edited local copy before applying."
	} else {
		archive, err := archivePath(c, opts)
		if err != nil {
			return "", false, err
		}
		previous, err := reviewText(archive + ".dist")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false, err
		}
		source, items, err := newOptions(left, incoming, previous)
		if err != nil {
			return "", false, fmt.Errorf("%w. Use v for visual editing or m for manual merge", err)
		}
		if len(items) == 0 {
			return "No new options found. Existing, disabled and previously supplied keys were kept.", false, nil
		}
		if choice == 'p' {
			items, err = pickOptions(reader, opts.Output, items)
			if err != nil {
				return "", false, err
			}
			if len(items) == 0 {
				return "No options selected.", false, nil
			}
		}
		output = source.add(items)
		notice = fmt.Sprintf("Staged %d new options. Kept existing local values.", len(items))
		if len(items) == 1 {
			notice = "Staged 1 new option. Kept existing local values."
		}
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	if d.path == "" {
		dir, err := os.MkdirTemp(filepath.Dir(c.Current), ".arise-review-*")
		if err != nil {
			return "", false, err
		}
		d.path = filepath.Join(dir, "proposed")
	}
	if err := atomicWriteFrom(c.Current, d.path, []byte(output)); err != nil {
		return "", false, err
	}
	d.local, d.incoming = local, incoming
	return notice, true, nil
}

func reviewUpdate(ctx context.Context, reader *bufio.Reader, opts Options, c Candidate, index, total int) (byte, error) {
	stored := mergedPath(c.New)
	selected, merged := c.New, stored
	if _, err := os.Lstat(stored); err == nil {
		selected = stored
	}
	var d draft
	defer func() { d.cleanup() }()
	notice := ""
	blocked := false
	showHelp := false
	compare := false
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		clearScreen(opts)
		left, right := c.Current, selected
		if compare {
			left, right = c.New, merged
			compare = false
		}
		if err := showDiff(ctx, opts, left, right); err != nil {
			return 0, fmt.Errorf("show diff: %w", err)
		}
		label := "incoming file"
		if selected == stored {
			label = "merged file"
		} else if selected == d.path {
			label = "staged local copy"
		}
		fmt.Fprintf(opts.Output, "\n[%d/%d] %s\n", index, total, c.Current)
		if selected == d.path {
			fmt.Fprintln(opts.Output, "The staged copy will be discarded if you skip or quit.")
		}
		if showHelp {
			printHelp(opts.Output)
			showHelp = false
		}
		if notice != "" {
			fmt.Fprintln(opts.Output, notice)
			notice = ""
		}
		fmt.Fprint(opts.Output, "  a add new options   p pick options    v visual merge    m manual merge\n  e edit   t toggle   l compare   z discard incoming   n skip   q quit   h help\n")
		if blocked {
			fmt.Fprint(opts.Output, "  Apply paused. Press t to select the incoming file or try another merge > ")
		} else {
			fmt.Fprintf(opts.Output, "  u apply %s > ", label)
		}
		decision, err := readDecision(reader)
		if err != nil {
			return 0, err
		}
		fmt.Fprintln(opts.Output)
		switch decision {
		case 'q', 'n':
			return decision, nil
		case 'h':
			showHelp = true
		case 'a', 'p', 'v':
			var changed bool
			notice, changed, err = d.stage(ctx, opts, c, reader, decision, selected)
			blocked = !changed && selected != d.path
			if err != nil {
				if errors.Is(err, io.EOF) || ctx.Err() != nil {
					return 0, err
				}
				notice = "Could not stage changes. " + err.Error()
				continue
			}
			if changed {
				selected, merged = d.path, d.path
			}
		case 'e':
			if err := runEditor(ctx, opts.Editor, selected); err != nil {
				fmt.Fprintf(opts.Error, "dispatch-conf: editor: %v\n", err)
			}
		case 'm':
			blocked = true
			if err := runMerge(ctx, opts.MergeCommand, stored, c.Current, selected); err != nil {
				fmt.Fprintf(opts.Error, "dispatch-conf: merge: %v\n", err)
				continue
			}
			metadata := c.New
			if selected == d.path {
				metadata = c.Current
			}
			if err := copyMetadata(metadata, stored); err != nil {
				return 0, err
			}
			selected, merged = stored, stored
			blocked = false
		case 't':
			if blocked {
				selected = c.New
				blocked = false
				continue
			}
			if selected == merged {
				selected = c.New
			} else if _, err := os.Lstat(merged); err == nil {
				selected = merged
			}
		case 'l':
			if _, err := os.Lstat(merged); err == nil {
				compare = true
				notice = "Comparing incoming defaults with the merged file."
			} else {
				notice = "No merge to compare yet."
			}
		case 'z':
			return decision, removeCandidateAndMerge(c.New, stored)
		case 'u':
			if blocked {
				continue
			}
			var validate func() error
			if selected == d.path {
				validate = func() error { return d.unchanged(c) }
				if err := validate(); err != nil {
					return 0, err
				}
				data, err := reviewText(d.path)
				if err != nil {
					return 0, err
				}
				if err := atomicWriteFrom(c.Current, d.path, []byte(data)); err != nil {
					return 0, err
				}
			}
			if err := replaceChecked(ctx, selected, c, opts, validate); err != nil {
				return 0, err
			}
			if selected != c.New {
				if err := os.Remove(c.New); err != nil && !errors.Is(err, os.ErrNotExist) {
					return 0, err
				}
			}
			_ = os.Remove(stored)
			return decision, postProcessArchive(c, opts)
		}
	}
}
