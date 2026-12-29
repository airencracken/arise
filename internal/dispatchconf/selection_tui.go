//go:build tui

package dispatchconf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Selection is an in-memory review of a single protected file. Its inputs
// stay private so only additions parsed from the original update can be used.
type Selection struct {
	candidate Candidate
	opts      Options
	inputs    draft
	previous  string
	source    settings
	items     []setting
}

func ReviewOptions(opts Options, c Candidate) (*Selection, error) {
	opts = normalize(opts)
	if c.Masked {
		return nil, errors.New("masked configuration")
	}
	for _, frozen := range opts.FrozenFiles {
		if c.Current == rooted(opts.Root, frozen) {
			return nil, errors.New("frozen configuration. Review with arise dispatch-conf")
		}
	}
	base, err := archivePath(c, opts)
	if err != nil {
		return nil, err
	}
	local, err := reviewText(c.Current)
	if err != nil {
		return nil, err
	}
	incoming, err := reviewText(c.New)
	if err != nil {
		return nil, err
	}
	previous, err := reviewText(base + ".dist")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	r := &Selection{candidate: c, opts: opts, inputs: draft{local: local, incoming: incoming}, previous: previous}
	r.source, r.items, err = newOptions(local, incoming, previous)
	return r, err
}
func (s *Selection) Text() (string, string) { return s.inputs.local, s.inputs.incoming }
func (s *Selection) Options() []string {
	var out []string
	for _, i := range s.items {
		label := i.line
		if i.id.section != "" {
			label = "[" + i.id.section + "] " + label
		}
		out = append(out, label)
	}
	return out
}
func (s *Selection) Preview(keep map[int]bool) string {
	var items []setting
	for i, item := range s.items {
		if keep[i] {
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return s.inputs.local
	}
	return s.source.add(items)
}

func (s *Selection) validate() error {
	found, err := discover(s.opts)
	if err != nil {
		return err
	}
	if len(found.superseded[s.candidate.Current]) > 0 {
		return errors.New("multiple pending versions. Use arise dispatch-conf to review them")
	}
	if _, err := os.Lstat(mergedPath(s.candidate.New)); !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot rule out an existing manual merge. Review with arise dispatch-conf")
	}
	if !slices.Contains(found.candidates, s.candidate) {
		return errors.New("pending configuration changed. Refresh before applying")
	}
	current, err := ReviewOptions(s.opts, s.candidate)
	if err != nil {
		return err
	}
	if s.inputs != current.inputs || s.previous != current.previous {
		return errors.New("configuration changed. Refresh before applying")
	}
	return nil
}

// Apply follows the manual merge path, without processing other updates or
// making automatic decisions. Validate again after the pre-update hook.
func (s *Selection) Apply(ctx context.Context, keep map[int]bool) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	data := s.Preview(keep)
	if data == s.inputs.local {
		return errors.New("select new options first")
	}
	if err = s.validate(); err != nil {
		return err
	}
	opts, c := s.opts, s.candidate
	if err = runHooks(ctx, opts.HookDir, "pre-session"); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, runHooks(context.WithoutCancel(ctx), opts.HookDir, "post-session")) }()
	if err = s.validate(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(c.Current), ".arise-review-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	proposed := filepath.Join(dir, "proposed")
	if err = atomicWriteFrom(c.Current, proposed, []byte(data)); err != nil {
		return err
	}
	// Keep the normal backup and distribution history without creating a
	// three-way merge file alongside the user's pending update.
	path, err := archivePath(c, opts)
	if err != nil {
		return err
	}
	if err = ensureArchiveParent(filepath.Dir(path), opts.ArchiveDir); err != nil {
		return err
	}
	if err = saveCurrent(c.Current, path); err != nil {
		return err
	}
	if err = atomicCopy(c.New, path+".dist.new"); err != nil {
		return err
	}
	if err = replaceChecked(ctx, proposed, c, opts, s.validate); err != nil {
		return err
	}
	if err = s.inputsMatchIncoming(); err != nil {
		return fmt.Errorf("configuration committed, incoming update retained: %w", err)
	}
	if err = os.Remove(c.New); err != nil {
		return err
	}
	return postProcessArchive(c, opts)
}
func (s *Selection) inputsMatchIncoming() error {
	incoming, err := reviewText(s.candidate.New)
	if err != nil {
		return err
	}
	if incoming != s.inputs.incoming {
		return errors.New("incoming file changed")
	}
	return nil
}
