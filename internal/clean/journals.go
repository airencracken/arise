package clean

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"golang.org/x/sys/unix"
)

type journalRecord struct {
	path  string
	state os.FileInfo
}

func journalRecords(ctx context.Context, base string) ([]journalRecord, error) {
	if !filepath.IsAbs(base) || filepath.Clean(base) == "/" {
		return nil, fmt.Errorf("unsafe journal directory %q", base)
	}
	var records []journalRecord
	var mount uint64
	check := func(path string, dir bool) (os.FileInfo, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 || info.IsDir() != dir || !dir && (!info.Mode().IsRegular() || st.Nlink != 1) {
			return nil, fmt.Errorf("unsafe journal path %q", path)
		}
		var stat unix.Statx_t
		if err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MNT_ID, &stat); err != nil {
			return nil, err
		}
		if stat.Mask&unix.STATX_MNT_ID == 0 || path != base && stat.Mnt_id != mount {
			return nil, fmt.Errorf("cannot verify journal mount %q", path)
		}
		mount = stat.Mnt_id
		return info, nil
	}
	if _, err := check(base, true); os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !d.IsDir() && d.Type()&os.ModeSymlink == 0 {
			continue
		}
		path := filepath.Join(base, d.Name())
		if _, err := check(path, true); err != nil {
			return nil, err
		}
		state, err := check(filepath.Join(path, "state.json"), false)
		if err != nil {
			return nil, err
		}
		records = append(records, journalRecord{path, state})
	}
	slices.SortStableFunc(records, func(a, b journalRecord) int { return b.state.ModTime().Compare(a.state.ModTime()) })
	return records, nil
}

// Inspect the complete store before removing anything. Only the selected
// root's committed records participate in the newest-N retention rule.
func cleanJournals(ctx context.Context, o Options, now time.Time) (Report, error) {
	s := Section{Kind: "journals", Items: []Item{}}
	r := Report{Preview: !o.Apply}
	if o.Apply {
		if _, err := os.Stat(o.VDB); err != nil {
			return r, err
		}
		lock, err := oplock.TryAcquireVDBContext(ctx, o.VDB)
		if err != nil {
			return r, err
		}
		defer lock.Release()
	}
	records, err := journalRecords(ctx, o.Journal)
	if err != nil {
		return r, err
	}
	if _, err := o.checkQueues(); err != nil {
		return r, err
	}
	var payloads []journal.Payload
	for _, rec := range records {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		j, err := journal.OpenFinished(rec.path)
		if err != nil {
			return r, err
		}
		if j.Status() != "committed" || j.Root() != filepath.Clean(o.Root) {
			continue
		}
		if o.Keep > 0 {
			o.Keep--
			continue
		}
		p, err := j.InspectPayload(ctx, now.Add(-max(o.Age, 24*time.Hour)))
		if err != nil {
			return r, err
		}
		if p.Files == 0 {
			continue
		}
		info, err := os.Lstat(filepath.Join(rec.path, "state.json"))
		if err != nil || !unchanged(info, rec.state) {
			return r, fmt.Errorf("journal state changed in %q", rec.path)
		}
		payloads = append(payloads, p)
		s.Items = append(s.Items, Item{filepath.Join(rec.path, "backups"), p.Bytes, fmt.Sprintf("committed %s, %d backup files", rec.state.ModTime().Local().Format("2006-01-02"), p.Files)})
		s.Bytes += p.Bytes
	}
	if o.Apply && len(payloads) > 0 {
		if _, err := o.checkQueues(); err != nil {
			return r, err
		}
		for _, p := range payloads {
			if err := p.Remove(ctx); err != nil {
				return r, err
			}
		}
	}
	r.Sections = []Section{s}
	r.Bytes = s.Bytes
	return r, nil
}
