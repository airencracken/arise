package sync

import (
	"bytes"
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/dsnet/compress/bzip2"
)

func TestWebRsyncDailyCutoff(t *testing.T) {
	for _, tc := range []struct{ now, day string }{
		{"2026-01-01T00:59:59Z", "20251230"},
		{"2026-01-01T01:00:00Z", "20251231"},
		{"2024-03-01T11:00:00+10:00", "20240229"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		if err != nil {
			t.Fatal(err)
		}
		if got := latestSnapshotDay(now).Format("20060102"); got != tc.day {
			t.Errorf("%s: got %s, want %s", tc.now, got, tc.day)
		}
	}
}

func webFixture(t *testing.T) (SyncConfig, *openpgp.Entity, string) {
	t.Helper()
	d := t.TempDir()
	mirror := filepath.Join(d, "mirror")
	if err := os.MkdirAll(filepath.Join(mirror, "snapshots"), 0755); err != nil {
		t.Fatal(err)
	}
	k, key := signingKey(t, true)
	cfg := SyncConfig{TargetDir: filepath.Join(d, "repo"), RepositoryName: "gentoo", SyncType: "webrsync", RepoURL: (&url.URL{Scheme: "file", Path: mirror}).String(), Archive: ArchiveOptions{KeyPath: key, DistDir: filepath.Join(d, "distfiles")}}
	return cfg, k, mirror
}

func webSnapshot(t *testing.T, mirror string, key *openpgp.Entity, day, stamp time.Time, repo string) string {
	t.Helper()
	files := overlayFiles("portage/", "1")
	files[0].body = repo + "\n"
	files = append(files, archiveFile{"portage/metadata/timestamp.x", fmt.Sprintf("%d some UTC date\n", stamp.Unix()), 0644})
	raw := makeOverlay(t, "tarball", files)
	var buf bytes.Buffer
	w, err := bzip2.NewWriter(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	name := "portage-" + day.Format("20060102") + ".tar.bz2"
	path := filepath.Join(mirror, "snapshots", name)
	writeSyncFixture(t, path, buf.Bytes())
	writeSyncFixture(t, path+".gpgsig", detachedSignature(t, key, buf.Bytes(), true))
	writeSyncFixture(t, path+".md5sum", fmt.Appendf(nil, "%x  %s\n", md5.Sum(buf.Bytes()), name))
	return path
}

func TestWebRsyncMirrorFallbackCacheAndCurrent(t *testing.T) {
	cfg, key, mirror := webFixture(t)
	day := latestSnapshotDay(time.Now())
	stamp := day.Add(24*time.Hour + 35*time.Minute)
	path := webSnapshot(t, mirror, key, day, stamp, "gentoo")
	srv := httptest.NewServer(http.FileServer(http.Dir(mirror)))
	defer srv.Close()
	cfg.RepoURL = "file:///nonexistent-arise-mirror " + srv.URL
	cfg.Archive.KeepSnapshots = true
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if got, err := snapshotTimestamp(cfg.TargetDir); err != nil || !got.Equal(stamp) {
		t.Fatalf("timestamp: %v %v", got, err)
	}
	old, err := os.Stat(cfg.TargetDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", ".md5sum", ".gpgsig"} {
		want, err := os.ReadFile(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(cfg.Archive.DistDir, filepath.Base(path)+suffix))
		if err != nil || !bytes.Equal(data, want) {
			t.Fatalf("cache %s: %v", suffix, err)
		}
	}
	srv.Close()
	cfg.RepoURL = srv.URL
	var stage string
	cfg.Progress = func(s, _ string) { stage = s }
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if now, err := os.Stat(cfg.TargetDir); err != nil || !os.SameFile(old, now) || stage != "unchanged" {
		t.Fatalf("rewrote current snapshot: %s %v", stage, err)
	}
	cfg.TargetDir = filepath.Join(t.TempDir(), "offline")
	cfg.Archive.KeepSnapshots = false
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatalf("reuse verified cache: %v", err)
	}
	writeSyncFixture(t, filepath.Join(cfg.Archive.DistDir, filepath.Base(path)+".gpgsig"), []byte("bad"))
	cfg.TargetDir = filepath.Join(t.TempDir(), "corrupt")
	if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("corrupt offline cache: %v", err)
	}
}

func TestWebRsyncPreservesPortageTreeOnFailure(t *testing.T) {
	for _, tc := range []struct{ problem, want string }{
		{"wrong-key", "signature"}, {"missing-signature", ".gpgsig"}, {"checksum", "checksum"},
		{"replayed", "expected window"}, {"future", "expected window"}, {"older", "newer repository"},
		{"identity", "identity"}, {"cancel", "canceled"},
	} {
		t.Run(tc.problem, func(t *testing.T) {
			cfg, key, mirror := webFixture(t)
			day := latestSnapshotDay(time.Now())
			// A Portage tree has a timestamp and no Arise-specific marker.
			for _, name := range []string{"profiles", "metadata"} {
				if err := os.MkdirAll(filepath.Join(cfg.TargetDir, name), 0755); err != nil {
					t.Fatal(err)
				}
			}
			writeSyncFixture(t, filepath.Join(cfg.TargetDir, "profiles/repo_name"), []byte("gentoo\n"))
			writeSyncFixture(t, filepath.Join(cfg.TargetDir, "metadata/timestamp.x"), fmt.Appendf(nil, "%d\n", day.Add(2*time.Hour).Unix()))
			old, err := os.Stat(cfg.TargetDir)
			if err != nil {
				t.Fatal(err)
			}
			stamp := day.Add(24 * time.Hour)
			repo := "gentoo"
			switch tc.problem {
			case "wrong-key":
				key, _ = signingKey(t, false)
			case "replayed":
				stamp = day.Add(-time.Hour)
			case "future":
				stamp = day.Add(72 * time.Hour)
			case "older":
				stamp = day.Add(time.Hour)
			case "identity":
				repo = "other"
			}
			path := webSnapshot(t, mirror, key, day, stamp, repo)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch tc.problem {
			case "missing-signature":
				if err := os.Remove(path + ".gpgsig"); err != nil {
					t.Fatal(err)
				}
			case "checksum":
				writeSyncFixture(t, path+".md5sum", []byte("bad"))
			case "cancel":
				cfg.Progress = func(stage, _ string) {
					if stage == "publish" {
						cancel()
					}
				}
			}
			if err := Sync(ctx, cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if now, err := os.Stat(cfg.TargetDir); err != nil || !os.SameFile(old, now) {
				t.Fatalf("lost repository: %v", err)
			}
		})
	}
}

func TestWebRsyncPortageTreeDailyFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // Static rescue without xz, rsync, GnuPG, or Python.
	cfg, key, mirror := webFixture(t)
	day := latestSnapshotDay(time.Now()).AddDate(0, 0, -1)
	webSnapshot(t, mirror, key, day, day.Add(24*time.Hour), "gentoo")
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.Archive.DistDir); !os.IsNotExist(err) {
		t.Fatal("kept unrequested cache")
	}
	day = day.AddDate(0, 0, 1)
	webSnapshot(t, mirror, key, day, day.Add(24*time.Hour), "gentoo")
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if stamp, err := snapshotTimestamp(cfg.TargetDir); err != nil || !stamp.Equal(day.Add(24*time.Hour)) {
		t.Fatalf("failed to advance snapshot: %s %v", stamp, err)
	}
}

func TestWebRsyncPreservesLegacyLocalData(t *testing.T) {
	for _, name := range []string{"distfiles", "packages", "local"} {
		t.Run(name, func(t *testing.T) {
			cfg, key, mirror := webFixture(t)
			day := latestSnapshotDay(time.Now())
			webSnapshot(t, mirror, key, day, day.Add(24*time.Hour), "gentoo")
			for _, dir := range []string{"profiles", "metadata", name} {
				if err := os.MkdirAll(filepath.Join(cfg.TargetDir, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			writeSyncFixture(t, filepath.Join(cfg.TargetDir, "profiles/repo_name"), []byte("gentoo\n"))
			writeSyncFixture(t, filepath.Join(cfg.TargetDir, "metadata/timestamp.x"), fmt.Appendf(nil, "%d\n", day.Unix()))
			file := filepath.Join(cfg.TargetDir, name, "user-data")
			writeSyncFixture(t, file, []byte("mine"))
			if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("expected a warning about %s, got %v", name, err)
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "mine" {
				t.Fatalf("lost local data: %q %v", data, err)
			}
		})
	}
}
