package sync

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
)

// Like emerge-webrsync, look for yesterday's snapshot after 01:00 UTC.
// Snapshot names refer to the day before their publication.
func latestSnapshotDay(now time.Time) time.Time {
	return now.UTC().Add(-time.Hour).Truncate(24*time.Hour).AddDate(0, 0, -1)
}

// Portage excludes these top-level paths when refreshing legacy /usr/portage
// trees. An atomic directory exchange cannot leave them in place.
func checkSnapshotLayout(dir string) error {
	for _, name := range []string{"distfiles", "local", "packages"} {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("webrsync: refusing to replace a tree containing %q. Choose an empty repository location to preserve local files", path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func snapshotTimestamp(dir string) (time.Time, error) {
	if err := checkSnapshotLayout(dir); err != nil {
		return time.Time{}, err
	}
	metadata := filepath.Join(dir, "metadata")
	fi, err := os.Lstat(metadata)
	if err != nil || !fi.IsDir() {
		return time.Time{}, errors.New("missing or invalid metadata directory")
	}
	path := filepath.Join(metadata, "timestamp.x")
	fi, err = os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4096 {
		return time.Time{}, errors.New("expected a webrsync repository with a regular metadata/timestamp.x")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	fields := strings.Fields(string(data))
	if len(fields) > 0 {
		seconds, err := strconv.ParseInt(fields[0], 10, 64)
		if err == nil && seconds > 0 && strconv.FormatInt(seconds, 10) == fields[0] {
			return time.Unix(seconds, 0).UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid Unix timestamp in %s", path)
}

func validateSnapshotTime(tree, name string, day, current, now time.Time) error {
	stamp, err := snapshotTimestamp(tree)
	if err != nil {
		return err
	}
	if stamp.Before(day) || stamp.After(day.Add(48*time.Hour)) || stamp.After(now.Add(time.Hour)) {
		return fmt.Errorf("webrsync: timestamp %s outside the expected window for %s", stamp, name)
	}
	if stamp.Before(current) {
		return fmt.Errorf("webrsync: refusing to replace a newer repository with %s", name)
	}
	return nil
}

func syncWebRsync(ctx context.Context, cfg SyncConfig, old os.FileInfo, work string) error {
	if !atom.ValidRepositoryName(cfg.RepositoryName) {
		return errors.New("webrsync: invalid repository name")
	}
	now := time.Now().UTC()
	var current time.Time
	if old != nil {
		entries, err := os.ReadDir(cfg.TargetDir)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			current, err = snapshotTimestamp(cfg.TargetDir)
			if err != nil {
				return err
			}
			if current.After(now.Add(time.Hour)) {
				return errors.New("webrsync: local metadata/timestamp.x is in the future, check the clock")
			}
		}
	}
	sources, err := snapshotSources(cfg)
	if err != nil {
		return err
	}
	day := latestSnapshotDay(now)
	for range 40 {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Portage treats timestamps within two hours of the projected
		// 00:45 generation time as current.
		if current.After(day.Add(22*time.Hour + 45*time.Minute)) {
			cfg.progress("unchanged", "Local repository is current")
			return nil
		}
		name, cached, err := findSnapshot(ctx, cfg, sources, work, day)
		if err != nil {
			return err
		}
		if name != "" {
			cfg.progress("extract", "Unpacking "+name)
			tree, err := unpackOverlay(ctx, filepath.Join(work, name), filepath.Join(work, "tree"), false)
			if err != nil {
				return fmt.Errorf("webrsync: unpack %s: %w", name, err)
			}
			staged := cfg
			staged.TargetDir = tree
			if err := validateRepositoryIdentity(staged); err != nil {
				return err
			}
			if err := validateSnapshotTime(tree, name, day, current, now); err != nil {
				return err
			}
			if cfg.Archive.KeepSnapshots && !cached {
				if err := keepSnapshot(cfg.Archive.DistDir, work, name); err != nil {
					return fmt.Errorf("webrsync: keep %s: %w", name, err)
				}
			}
			return publishArchive(ctx, cfg, old, tree)
		}
		day = day.AddDate(0, 0, -1)
	}
	return errors.New("webrsync: no snapshot found in the last 40 days, check GENTOO_MIRRORS and the system clock")
}

var snapshotParts = []struct {
	suffix string
	limit  int64
}{{".md5sum", 4096}, {".gpgsig", maxSignatureBytes}, {"", maxArchiveBytes}}

func snapshotSources(cfg SyncConfig) ([]string, error) {
	if cfg.Archive.KeepSnapshots || cfg.Archive.DistDir != "" {
		dir := cfg.Archive.DistDir
		if !filepath.IsAbs(dir) {
			return nil, errors.New("webrsync: expected an absolute DISTDIR")
		}
		target, err := filepath.Abs(cfg.TargetDir)
		if err != nil {
			return nil, err
		}
		if rel, err := filepath.Rel(target, dir); err != nil || filepath.IsLocal(rel) {
			return nil, errors.New("webrsync: keep DISTDIR outside the repository")
		}
	}
	var sources []string
	if cfg.Archive.DistDir != "" {
		sources = append(sources, (&url.URL{Scheme: "file", Path: cfg.Archive.DistDir}).String())
	}
	for _, mirror := range strings.Fields(cfg.RepoURL) {
		u, err := url.Parse(mirror)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/snapshots") {
			u = u.JoinPath("snapshots")
		}
		sources = append(sources, u.String())
	}
	return sources, nil
}

// A missing checksum indicates that this name is unavailable. Once a mirror
// advertises a snapshot, a failed check must never silently select older data.
func findSnapshot(ctx context.Context, cfg SyncConfig, sources []string, work string, day time.Time) (string, bool, error) {
	date := day.Format("20060102")
	cfg.progress("download", "Looking for snapshot "+date)
	names := []string{cfg.RepositoryName + "-" + date + ".tar.xz", cfg.RepositoryName + "-" + date + ".tar.bz2"}
	if cfg.RepositoryName == "gentoo" {
		names = append(names, "portage-"+date+".tar.xz", "portage-"+date+".tar.bz2")
	}
	// A static rescue binary can unpack bzip2 without an external xz.
	_, xzErr := exec.LookPath("xz")
	var failures []error
	for i, source := range sources {
		cache := i == 0 && cfg.Archive.DistDir != ""
		for _, name := range names {
			if xzErr != nil && strings.HasSuffix(name, ".xz") {
				continue
			}
			if err := ctx.Err(); err != nil {
				return "", false, err
			}
			found, err := fetchSnapshot(ctx, cfg, source, work, name)
			if err == nil && found {
				fmt.Fprintf(cfg.Output, "Using %s from %s\n", name, source)
				return name, cache, nil
			}
			if err != nil {
				failures = append(failures, fmt.Errorf("webrsync: %s: %w", name, err))
				if !cache {
					break
				}
			}
		}
	}
	return "", false, errors.Join(failures...)
}

func fetchSnapshot(ctx context.Context, cfg SyncConfig, source, work, name string) (bool, error) {
	path := filepath.Join(work, name)
	complete := false
	defer func() {
		if !complete {
			for _, part := range snapshotParts {
				_ = os.Remove(path + part.suffix)
			}
		}
	}()
	for i, part := range snapshotParts {
		uri, err := url.JoinPath(source, name+part.suffix)
		if err != nil {
			return false, err
		}
		cfg.RepoURL = uri
		_, _, err = downloadArchive(ctx, cfg, path+part.suffix, "", part.limit)
		if i == 0 && errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("fetch %s%s: %w", name, part.suffix, err)
		}
	}
	// MD5 is the legacy mirror transfer check. Only a trusted OpenPGP
	// signature authorizes unpacking, including when reusing DISTDIR.
	if err := checkSnapshotDigest(ctx, path); err != nil {
		return false, err
	}
	if err := verifyArchive(ctx, cfg, path, path+".gpgsig"); err != nil {
		return false, err
	}
	complete = true
	return true, nil
}

func checkSnapshotDigest(ctx context.Context, path string) error {
	checksum, err := os.ReadFile(path + ".md5sum")
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, archiveReader{ctx, f}); err != nil {
		return err
	}
	fields := strings.Fields(string(checksum))
	if len(fields) == 0 || !strings.EqualFold(fields[0], fmt.Sprintf("%x", h.Sum(nil))) {
		return errors.New("snapshot checksum mismatch")
	}
	return nil
}

func keepSnapshot(dir, work, name string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, part := range snapshotParts {
		file := name + part.suffix
		src, err := os.Open(filepath.Join(work, file))
		if err != nil {
			return err
		}
		defer src.Close()
		dst, err := os.CreateTemp(dir, ".snapshot-")
		if err != nil {
			return err
		}
		defer os.Remove(dst.Name())
		_, err = io.Copy(dst, src)
		if err = errors.Join(err, dst.Chmod(0644), dst.Close()); err != nil {
			return err
		}
		if err := os.Rename(dst.Name(), filepath.Join(dir, file)); err != nil {
			return err
		}
	}
	return nil
}
