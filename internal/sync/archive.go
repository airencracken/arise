package sync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/oplock"
	"golang.org/x/sys/unix"
)

const maxArchiveBytes = 256 << 20

// Sync an entire snapshot. Keep the lock outside the directory exchanged at
// publication. In particular, never unpack into or empty a live repository.
func syncArchive(ctx context.Context, cfg SyncConfig, isZip bool) error {
	cfg.TargetDir = filepath.Clean(cfg.TargetDir)
	lock, err := oplock.TryAcquirePath(cfg.TargetDir)
	if err != nil {
		return err
	}
	defer lock.Release()
	old, etag, err := archiveTarget(&cfg)
	if err != nil {
		return fmt.Errorf("sync: check archive destination %q: %w", cfg.TargetDir, err)
	}
	work, err := os.MkdirTemp(filepath.Dir(cfg.TargetDir), ".arise-archive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	cfg.progress("download", "Fetching repository archive")
	archive := filepath.Join(work, "download")
	tag, unchanged, err := downloadArchive(ctx, cfg, archive, etag)
	if err != nil {
		return fmt.Errorf("sync: fetch repository archive: %w", err)
	}
	if unchanged {
		cfg.progress("unchanged", "Already up to date")
		return nil
	}

	cfg.progress("extract", "Unpacking repository archive")
	tree, err := unpackOverlay(ctx, archive, filepath.Join(work, "tree"), isZip)
	if err != nil {
		return fmt.Errorf("sync: unpack repository archive: %w", err)
	}
	staged := cfg
	staged.TargetDir = tree
	if err := validateRepositoryIdentity(staged); err != nil {
		return err
	}
	// Match Portage's zipfile backend, including an empty .info without an ETag.
	var info string
	if tag != "" {
		info = "etag " + tag + "\n"
	}
	if err := os.WriteFile(filepath.Join(tree, ".info"), []byte(info), 0644); err != nil {
		return err
	}
	var changes ChangeSummary
	if cfg.Changes != nil {
		cfg.progress("changes", "Calculating package changes")
		before, err := snapshotRepositoryEbuilds(cfg.TargetDir)
		if err != nil {
			return err
		}
		after, err := snapshotRepositoryEbuilds(tree)
		if err != nil {
			return err
		}
		changes = compareRepositoryEbuildSnapshots(before, after)
	}

	cfg.progress("publish", "Publishing repository snapshot")
	flags := uint(unix.RENAME_NOREPLACE)
	if old != nil {
		current, err := os.Lstat(cfg.TargetDir)
		if err != nil || !os.SameFile(old, current) || old.ModTime() != current.ModTime() {
			return errors.New("sync: archive destination changed during download, retry the sync")
		}
		// A private destination must not become public on replacement.
		if err := os.Chmod(tree, old.Mode().Perm()&0755); err != nil {
			return err
		}
		flags = unix.RENAME_EXCHANGE
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, tree, unix.AT_FDCWD, cfg.TargetDir, flags); err != nil {
		return fmt.Errorf("sync: publish repository snapshot: %w", err)
	}
	if cfg.Changes != nil {
		cfg.Changes(changes)
	}
	return nil
}

// An empty directory is fine for a first sync. Otherwise require the marker
// written by Portage or Arise and a matching identity before replacing a tree.
func archiveTarget(cfg *SyncConfig) (os.FileInfo, string, error) {
	dir := cfg.TargetDir
	old, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if !old.IsDir() {
		return nil, "", errors.New("expected a directory, refusing files and symlinks")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return old, "", err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case ".git", ".hg", ".svn", "CVS":
			return nil, "", errors.New("refusing to replace a version-controlled checkout, choose an empty location")
		}
	}
	path := filepath.Join(dir, ".info")
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4096 {
		return nil, "", errors.New("missing or invalid archive .info, choose an empty location to keep local files safe")
	}
	profiles, err := os.Lstat(filepath.Join(dir, "profiles"))
	if err != nil || !profiles.IsDir() {
		return nil, "", errors.New("missing or invalid profiles directory")
	}
	namePath := filepath.Join(dir, "profiles", "repo_name")
	id, err := os.Lstat(namePath)
	if err != nil || !id.Mode().IsRegular() || id.Size() > 4096 {
		return nil, "", errors.New("missing or invalid profiles/repo_name")
	}
	if cfg.RepositoryName == "" {
		data, err := os.ReadFile(namePath)
		if err != nil {
			return nil, "", err
		}
		cfg.RepositoryName = strings.TrimSpace(string(data))
		if cfg.RepositoryName == "" {
			return nil, "", errors.New("empty profiles/repo_name")
		}
	} else if err := validateRepositoryIdentity(*cfg); err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return old, "", nil
	}
	if len(fields) != 2 || fields[0] != "etag" {
		return nil, "", errors.New("invalid archive .info, expected a Portage etag record")
	}
	return old, fields[1], nil
}

func downloadArchive(ctx context.Context, cfg SyncConfig, path, etag string) (string, bool, error) {
	u, err := url.Parse(cfg.RepoURL)
	if err != nil {
		return "", false, err
	}
	var src io.ReadCloser
	var tag string
	switch u.Scheme {
	case "file":
		if (u.Host != "" && u.Host != "localhost") || !filepath.IsAbs(u.Path) || u.User != nil {
			return "", false, errors.New("expected a local file:///absolute/path URI")
		}
		file, err := filepath.EvalSymlinks(u.Path)
		if err != nil {
			return "", false, err
		}
		if dir, err := filepath.EvalSymlinks(cfg.TargetDir); err == nil {
			dir, err = filepath.Abs(dir)
			if err != nil || strings.HasPrefix(file, dir+"/") {
				return "", false, errors.New("keep the source archive outside the repository being replaced")
			}
		}
		fi, err := os.Stat(file)
		if err != nil || !fi.Mode().IsRegular() {
			return "", false, errors.New("expected a regular archive file")
		}
		src, err = os.Open(file)
		if err != nil {
			return "", false, err
		}
	case "https", "http":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.RepoURL, nil)
		if err != nil {
			return "", false, err
		}
		req.Header.Set("Accept-Encoding", "identity")
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		client := http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || (via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https") {
				return errors.New("too many redirects or insecure archive redirect")
			}
			return nil
		}}
		resp, err := client.Do(req)
		if err != nil {
			return "", false, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			if resp.StatusCode == http.StatusNotModified && etag != "" {
				return "", true, nil
			}
			return "", false, fmt.Errorf("unexpected HTTP response %s", resp.Status)
		}
		src = resp.Body
		if value := resp.Header.Get("ETag"); len(value) <= 4000 && !strings.ContainsAny(value, " \r\n\t") {
			tag = value
		}
	default:
		return "", false, errors.New("use https://, http://, or file:/// for an archive sync-uri")
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", false, err
	}
	n, err := io.Copy(dst, io.LimitReader(archiveReader{ctx, src}, maxArchiveBytes+1))
	if err = errors.Join(err, dst.Close()); err != nil {
		return "", false, err
	}
	if n > maxArchiveBytes {
		return "", false, errors.New("repository archive exceeds 256 MiB")
	}
	return tag, false, nil
}

type archiveReader struct {
	ctx context.Context
	r   io.Reader
}

func (r archiveReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}
