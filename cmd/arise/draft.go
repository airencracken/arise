package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// Deliberately independent of the review, approval, and transaction formats.
type draftDocument struct {
	Schema   int            `json:"schema"`
	Requests []draftRequest `json:"requests"`
}

type draftRequest struct {
	Target string   `json:"target"`
	Remove bool     `json:"remove,omitempty"`
	Use    []string `json:"use,omitempty"`
}

func (set pendingSet) document() draftDocument {
	d := draftDocument{Schema: 1}
	for _, cp := range slices.Sorted(maps.Keys(set)) {
		item := set[cp]
		d.Requests = append(d.Requests, draftRequest{item.target, item.remove, item.use.lines()})
	}
	return d
}

func (d draftDocument) requests() (pendingSet, error) {
	if d.Schema != 1 || len(d.Requests) == 0 {
		return nil, fmt.Errorf("expected a nonempty schema 1 draft")
	}
	set := pendingSet{}
	for _, req := range d.Requests {
		cp, err := explorePackage(req.Target)
		if err != nil || strings.HasPrefix(req.Target, "-") || strings.ContainsAny(req.Target, " \t\r\n") {
			return nil, fmt.Errorf("invalid target %q", req.Target)
		}
		if _, dup := set[cp]; dup {
			return nil, fmt.Errorf("multiple requests for %s", cp)
		}
		if req.Remove && (!strings.HasPrefix(req.Target, "=") || len(req.Use) > 0) {
			return nil, fmt.Errorf("removal requires an exact =category/package-version without USE edits")
		}
		item := pendingItem{target: req.Target, remove: req.Remove, use: useDraft{}}
		for _, line := range req.Use {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return nil, fmt.Errorf("expected a package:slot and flags in %q", line)
			}
			for _, flag := range fields[1:] {
				key := useEdit{fields[0], strings.TrimPrefix(flag, "-")}
				if _, dup := item.use[key]; dup {
					return nil, fmt.Errorf("repeated USE edit %q", line)
				}
				item.use[key] = !strings.HasPrefix(flag, "-")
			}
		}
		set[cp] = item
	}
	var check pendingReview
	if err := check.collect(set); err != nil {
		return nil, err
	}
	return set, nil
}

const maxDraftBytes = 1 << 20

var draftName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func openDraftDir(create bool) (*os.Root, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(base) {
		return nil, fmt.Errorf("use an absolute configuration directory")
	}
	path := filepath.Join(base, "arise", "drafts")
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return nil, fmt.Errorf("expected a private drafts directory owned by the current user at %q", path)
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	if opened, e := root.Stat("."); e != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, fmt.Errorf("draft directory changed while opening")
	}
	return root, nil
}

func listDrafts() ([]string, error) {
	names := []string{}
	root, err := openDraftDir(false)
	if errors.Is(err, os.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".json"); ok && draftName.MatchString(name) && entry.Type().IsRegular() {
			names = append(names, name)
		}
	}
	return names, nil
}

func loadDraft(name string) (pendingSet, error) {
	if !draftName.MatchString(name) {
		return nil, fmt.Errorf("invalid draft name %q", name)
	}
	root, err := openDraftDir(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	original, err := root.Lstat(name + ".json")
	if err != nil {
		return nil, err
	}
	if !original.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular draft file")
	}
	f, err := root.OpenFile(name+".json", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(original, info) {
		return nil, fmt.Errorf("draft changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxDraftBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxDraftBytes {
		return nil, fmt.Errorf("draft exceeds 1 MiB")
	}
	var d draftDocument
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("trailing draft data")
	}
	return d.requests()
}

func saveDraft(name string, set pendingSet) error {
	if *pretend {
		return fmt.Errorf("cannot save drafts in pretend mode")
	}
	if !draftName.MatchString(name) {
		return fmt.Errorf("use 1–64 letters, digits, dots, underscores, or hyphens, starting with a letter or digit")
	}
	d := set.document()
	if _, err := d.requests(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxDraftBytes {
		return fmt.Errorf("draft exceeds 1 MiB")
	}
	root, err := openDraftDir(true)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := ".draft-" + rand.Text()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = root.Link(tmp, name+".json")
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("draft %q already exists. Choose another name", name)
	}
	return err
}

func draftArgs(args []string) (pendingSet, error) {
	d := draftDocument{Schema: 1}
	for len(args) > 0 {
		token := args[0]
		args = args[1:]
		if token == "--use" {
			last := len(d.Requests) - 1
			if last < 0 || len(args) == 0 {
				return nil, fmt.Errorf("put --use 'package:slot flags' after a target")
			}
			d.Requests[last].Use = append(d.Requests[last].Use, args[0])
			args = args[1:]
			continue
		}
		req := draftRequest{Target: token}
		if token == "--remove" && len(args) > 0 {
			req.Target, req.Remove = args[0], true
			args = args[1:]
		}
		d.Requests = append(d.Requests, req)
	}
	return d.requests()
}

func runDraft(ctx context.Context, w io.Writer, args []string) error {
	if *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" {
		return fmt.Errorf("drafts cannot accept or save approvals")
	}
	if len(args) == 3 && args[0] == "compare" && args[1] != "" {
		c, err := compareDrafts(ctx, args[1], args[2], nil)
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(w).Encode(c)
		}
		_, err = fmt.Fprintf(w, "%s\n\n%s\n\n%s\n", c.table(), c.Left.text(), c.Right.text())
		return err
	}
	if len(args) == 1 && args[0] == "list" {
		names, err := listDrafts()
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(w).Encode(names)
		}
		for _, name := range names {
			fmt.Fprintln(w, name)
		}
		return nil
	}
	if len(args) < 2 {
		return fmt.Errorf("use draft list, save NAME TARGET..., show NAME, or preview NAME [--fixes | --without CATEGORY/PACKAGE]")
	}
	name := args[1]
	if args[0] == "save" {
		set, err := draftArgs(args[2:])
		if err != nil {
			return err
		}
		if err := saveDraft(name, set); err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(w).Encode(set.document())
		}
		fmt.Fprintf(w, "Saved %s. Review with arise draft preview %s\n", name, name)
		return nil
	}
	fixes := args[0] == "preview" && len(args) == 3 && args[2] == "--fixes"
	if !fixes && !(args[0] == "show" && len(args) == 2 || args[0] == "preview" && (len(args) == 2 || len(args) == 4 && args[2] == "--without")) {
		return fmt.Errorf("use draft show NAME or draft preview NAME [--fixes | --without CATEGORY/PACKAGE]")
	}
	set, err := loadDraft(name)
	if err != nil {
		return err
	}
	if fixes {
		report, err := searchPending(ctx, set)
		if err != nil {
			return err
		}
		return report.write(w, *jsonOutput)
	}
	if args[0] == "show" {
		d := set.document()
		if *jsonOutput {
			return json.NewEncoder(w).Encode(d)
		}
		for _, req := range d.Requests {
			action := "install"
			if req.Remove {
				action = "remove"
			} else if setName.MatchString(req.Target) {
				action = "update"
			}
			fmt.Fprintln(w, action, req.Target)
			for _, line := range req.Use {
				fmt.Fprintln(w, "  USE", line)
			}
		}
		return nil
	}
	if len(args) == 4 {
		diff, err := compareRequests(ctx, set, args[3])
		if err != nil {
			return err
		}
		if *jsonOutput {
			return json.NewEncoder(w).Encode(diff)
		}
		fmt.Fprintln(w, diff.text())
		return nil
	}
	var r pendingReview
	if err := r.preview(ctx, set); err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(w).Encode(struct {
			Stage     string       `json:"stage"`
			Use       []string     `json:"use"`
			Actions   []jsonAction `json:"actions"`
			Uninstall []jsonAction `json:"uninstall"`
			Later     []string     `json:"later"`
			Warnings  []string     `json:"warnings"`
		}{r.stage, r.use.lines(), r.plan.Actions, r.plan.Uninstall, r.later, r.warnings})
	}
	fmt.Fprintln(w, "Preview only ·", r.stage, "·", r.summary())
	for _, line := range r.use.lines() {
		fmt.Fprintln(w, "  USE", line)
	}
	for _, a := range slices.Concat(r.plan.Actions, r.plan.Uninstall) {
		fmt.Fprintln(w, a.Action, reportText(a.CPV+"::"+a.Repository))
	}
	for _, target := range r.later {
		fmt.Fprintln(w, "Later removal", target)
	}
	for _, warning := range r.warnings {
		fmt.Fprintln(w, "Warning", reportText(warning))
	}
	return nil
}
