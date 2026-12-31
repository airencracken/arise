package sync

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsnet/compress/bzip2"
	"github.com/klauspost/compress/zstd"
)

type archiveFile struct {
	name, body string
	mode       os.FileMode
}

func overlayFiles(prefix, version string) []archiveFile {
	return []archiveFile{
		{prefix + "profiles/repo_name", "demo\n", 0644},
		{prefix + "app-test/tool/tool-" + version + ".ebuild", "EAPI=8\nDESCRIPTION=\"Tool\"\n", 0644},
		{prefix + "scripts/tool", "#!/bin/sh\n", 0755},
	}
}

func makeOverlay(t *testing.T, kind string, files []archiveFile) []byte {
	t.Helper()
	var data bytes.Buffer
	if kind == "zipfile" {
		w := zip.NewWriter(&data)
		for _, f := range files {
			h := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
			h.SetMode(f.mode)
			dst, err := w.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(dst, f.body); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return data.Bytes()
	}
	w := tar.NewWriter(&data)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Size: int64(len(f.body)), Mode: int64(f.mode.Perm())}
		if f.mode&os.ModeSymlink != 0 {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, f.body, 0
		}
		if f.name == "pax_global_header" {
			h.Typeflag = tar.TypeXGlobalHeader
			h.PAXRecords = map[string]string{"comment": "git commit"}
		}
		if f.mode.IsDir() {
			h.Typeflag = tar.TypeDir
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size != 0 {
			if _, err := io.WriteString(w, f.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func archiveConfig(t *testing.T, kind string, data []byte) SyncConfig {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "local snapshot")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	return SyncConfig{SyncType: kind, RepoURL: (&url.URL{Scheme: "file", Path: source}).String(), RepositoryName: "demo", TargetDir: filepath.Join(dir, "repo")}
}

func TestArchiveSyncPortageZipfile(t *testing.T) {
	a := makeOverlay(t, "zipfile", overlayFiles("demo-main/", "1"))
	b := makeOverlay(t, "zipfile", overlayFiles("another/release/", "2"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("If-None-Match") {
		case "":
			w.Header().Set("ETag", `"first"`)
			w.Write(a)
		case `"first"`:
			w.Header().Set("ETag", `W/"next"`)
			w.Write(b)
		case `W/"next"`:
			w.WriteHeader(http.StatusNotModified)
		default:
			t.Errorf("unexpected ETag %q", r.Header.Get("If-None-Match"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	var stage string
	var reports []ChangeSummary
	cfg := SyncConfig{SyncType: "zipfile", RepoURL: server.URL + "/download", TargetDir: dir, RepositoryName: "demo",
		Progress: func(s, _ string) { stage = s }, Changes: func(c ChangeSummary) { reports = append(reports, c) }}
	for _, tag := range []string{`"first"`, `W/"next"`} {
		if err := Sync(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, ".info")); err != nil || string(got) != "etag "+tag+"\n" {
			t.Fatalf("Portage .info = %q, %v", got, err)
		}
	}
	if len(reports) != 2 || len(reports[1].Packages) != 1 || reports[1].Packages[0].Kind != "upgrade" {
		t.Fatalf("reports: %+v", reports)
	}
	if _, err := os.Stat(filepath.Join(dir, "app-test/tool/tool-1.ebuild")); !os.IsNotExist(err) {
		t.Fatalf("stale ebuild: %v", err)
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(dir)
	if err != nil || !os.SameFile(before, after) || stage != "unchanged" || len(reports) != 2 {
		t.Fatalf("304 republished tree: %v %s %+v", err, stage, reports)
	}
}

func TestArchiveSyncTarball(t *testing.T) {
	files := append([]archiveFile{{"pax_global_header", "", 0}, {"./", "", os.ModeDir | 0755}}, overlayFiles("./", "1")...)
	raw := makeOverlay(t, "tarball", files)
	for _, codec := range []string{"tar", "gzip", "bzip2", "xz", "zstd"} {
		t.Run(codec, func(t *testing.T) {
			data := raw
			if codec != "tar" {
				if _, err := exec.LookPath(codec); err != nil {
					t.Skipf("no %s fixture encoder", codec)
				}
				cmd := exec.CommandContext(t.Context(), codec, "-c")
				cmd.Stdin = bytes.NewReader(raw)
				var err error
				if data, err = cmd.Output(); err != nil {
					t.Fatal(err)
				}
			}
			cfg := archiveConfig(t, "tarball", data)
			if err := Sync(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			if info, err := os.Stat(filepath.Join(cfg.TargetDir, "scripts/tool")); err != nil || info.Mode().Perm()&0111 == 0 {
				t.Fatalf("executable: %v %v", info, err)
			}
		})
	}
}

func TestArchiveSyncRejectsUnsafeSnapshotsBeforePublishing(t *testing.T) {
	for _, kind := range []string{"zipfile", "tarball"} {
		t.Run(kind, func(t *testing.T) {
			good := makeOverlay(t, kind, overlayFiles("release/", "1"))
			cfg := archiveConfig(t, kind, good)
			if err := Sync(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			old, err := os.Stat(cfg.TargetDir)
			if err != nil {
				t.Fatal(err)
			}
			info := filepath.Join(cfg.TargetDir, ".info")
			if err := os.WriteFile(info, []byte("etag old\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cfg.Changes = func(ChangeSummary) { t.Error("changes reported on failure") }
			u, err := url.Parse(cfg.RepoURL)
			if err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(filepath.Dir(cfg.TargetDir), "outside")
			check := func(t *testing.T, ctx context.Context, data []byte) {
				t.Helper()
				if err := os.WriteFile(u.Path, data, 0600); err != nil {
					t.Fatal(err)
				}
				if err := Sync(ctx, cfg); err == nil || (ctx.Err() != nil && !errors.Is(err, ctx.Err())) {
					t.Fatalf("sync error: %v", err)
				}
				if now, err := os.Stat(cfg.TargetDir); err != nil || !os.SameFile(old, now) {
					t.Fatalf("replaced original repository: %v", err)
				}
				if d, err := os.ReadFile(info); err != nil || string(d) != "etag old\n" {
					t.Fatalf("changed .info: %q, %v", d, err)
				}
				if _, err := os.Stat(outside); !os.IsNotExist(err) {
					t.Errorf("wrote outside: %v", err)
				}
				if files, err := filepath.Glob(filepath.Join(filepath.Dir(cfg.TargetDir), ".arise-archive-*")); err != nil || len(files) != 0 {
					t.Errorf("staging leak: %v, %v", files, err)
				}
			}
			for name, f := range map[string]archiveFile{
				"parent":    {"../../outside", "data", 0644},
				"absolute":  {outside, "data", 0644},
				"link":      {"release/link", outside, os.ModeSymlink | 0777},
				"duplicate": {"release/./profiles/repo_name", "demo\n", 0644},
				"metadata":  {"release/.info", "etag fake\n", 0644},
				"git":       {"release/.git/config", "local", 0644},
				"mixed":     {"loose", "ignore", 0644},
				"ambiguous": {"other/profiles/repo_name", "demo\n", 0644},
			} {
				t.Run(name, func(t *testing.T) {
					check(t, t.Context(), makeOverlay(t, kind, append(overlayFiles("release/", "2"), f)))
				})
			}
			bad := overlayFiles("", "2")
			bad[0].body = "wrong\n"
			check(t, t.Context(), makeOverlay(t, kind, bad))
			check(t, t.Context(), makeOverlay(t, kind, bad[1:]))
			check(t, t.Context(), good[:len(good)-1])
			if kind == "tarball" {
				check(t, t.Context(), good[:len(good)-1024])
				check(t, t.Context(), append(bytes.Clone(good), 1))
				var buf bytes.Buffer
				z := gzip.NewWriter(&buf)
				if _, err := z.Write(good); err != nil {
					t.Fatal(err)
				}
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
				b := buf.Bytes()
				b[len(b)-8] ^= 1
				check(t, t.Context(), b)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg.Progress = func(stage, _ string) {
				if stage == "publish" {
					cancel()
				}
			}
			check(t, ctx, good)
		})
	}
}

func TestArchiveSyncProtectsExistingDestinations(t *testing.T) {
	data := makeOverlay(t, "zipfile", overlayFiles("", "1"))
	for _, entry := range []string{"local-file", ".git", ".info", "symlink"} {
		t.Run(entry, func(t *testing.T) {
			cfg := archiveConfig(t, "zipfile", data)
			if entry == "symlink" {
				if err := os.Symlink(t.TempDir(), cfg.TargetDir); err != nil {
					t.Fatal(err)
				}
			} else {
				if entry == ".git" {
					if err := Sync(t.Context(), cfg); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Mkdir(cfg.TargetDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cfg.TargetDir, entry), []byte("private"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.Lstat(cfg.TargetDir)
			if err != nil {
				t.Fatal(err)
			}
			if err := Sync(t.Context(), cfg); err == nil {
				t.Fatal("overwrote local tree")
			}
			if after, err := os.Lstat(cfg.TargetDir); err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Fatalf("destination changed: %v", err)
			}
		})
	}
}

func TestArchiveSyncRequiresSuccessfulDownload(t *testing.T) {
	for _, code := range []int{http.StatusNotModified, http.StatusPartialContent, http.StatusNotFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			data := makeOverlay(t, "zipfile", overlayFiles("", "1"))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				w.Write(data)
			}))
			defer srv.Close()
			cfg := SyncConfig{TargetDir: filepath.Join(t.TempDir(), "repo"), RepoURL: srv.URL, SyncType: "zipfile", RepositoryName: "demo"}
			if err := Sync(t.Context(), cfg); err == nil {
				t.Fatal("accepted bad status")
			}
			if _, err := os.Lstat(cfg.TargetDir); !os.IsNotExist(err) {
				t.Fatal("published invalid download")
			}
		})
	}
}

func TestArchiveSyncPublicationRace(t *testing.T) {
	for _, exists := range []bool{false, true} {
		name := "first sync"
		if exists {
			name = "replacement"
		}
		t.Run(name, func(t *testing.T) {
			cfg := archiveConfig(t, "zipfile", makeOverlay(t, "zipfile", overlayFiles("", "1")))
			if exists {
				if err := Sync(t.Context(), cfg); err != nil {
					t.Fatal(err)
				}
			}
			local := filepath.Join(cfg.TargetDir, "local-work")
			cfg.Progress = func(stage, _ string) {
				if stage != "publish" {
					return
				}
				if exists {
					if err := os.Rename(cfg.TargetDir, cfg.TargetDir+"-saved"); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Mkdir(cfg.TargetDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(local, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := Sync(t.Context(), cfg); err == nil {
				t.Fatal("replaced concurrent checkout")
			}
			if data, err := os.ReadFile(local); err != nil || string(data) != "keep" {
				t.Fatalf("lost concurrent checkout: %q %v", data, err)
			}
		})
	}
}

func TestArchiveSyncProtectsPrivateTreeAndLocalSource(t *testing.T) {
	data := makeOverlay(t, "tarball", overlayFiles("demo-main/", "1"))
	cfg := archiveConfig(t, "tarball", data)
	if err := os.Mkdir(cfg.TargetDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(cfg.TargetDir); err != nil || fi.Mode().Perm() != 0700 {
		t.Fatalf("private repository permissions: %v %v", fi, err)
	}
	source := filepath.Join(cfg.TargetDir, "input.tar")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	cfg.RepoURL = (&url.URL{Scheme: "file", Path: source}).String()
	if err := Sync(t.Context(), cfg); err == nil {
		t.Fatal("accepted self-deleting source")
	}
	if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("lost source: %v", err)
	}
}

func TestArchiveSyncRejectsOversizedMember(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	if err := w.WriteHeader(&tar.Header{Name: "big", Size: maxOverlayFile + 1, Mode: 0644}); err != nil {
		t.Fatal(err)
	}
	cfg := archiveConfig(t, "tarball", b.Bytes())
	if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "extraction limits") {
		t.Fatalf("expected size rejection before reading data, got %v", err)
	}
}

// Exercise the installed backend itself when available. The native fixture
// above also runs on rescue systems with no Python or Portage installation.
func TestArchiveSyncAlternatesWithInstalledPortage(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python unavailable for Portage comparison")
	}
	const script = `
import sys
from types import SimpleNamespace
try:
    from portage.sync.modules.zipfile.zipfile import ZipFile
except ModuleNotFoundError:
    sys.exit(77)
repo = ZipFile()
repo.repo = SimpleNamespace(location=sys.argv[1], sync_uri=sys.argv[2])
result = repo.sync()
expected = (0, sys.argv[3] == "first")
if result != expected or repo.retrieve_head() != (0, sys.argv[3]):
    sys.exit("unexpected Portage result %r, head %r" % (result, repo.retrieve_head()))
`
	dirs := []archiveFile{{"tree/", "", os.ModeDir | 0755}, {"tree/profiles/", "", os.ModeDir | 0755}}
	data := makeOverlay(t, "zipfile", append(dirs, overlayFiles("tree/", "1")[0]))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("If-None-Match") {
		case "":
			w.Header().Set("ETag", "first")
		case "first":
			w.Header().Set("ETag", "second")
		case "second":
			w.WriteHeader(http.StatusNotModified)
			return
		default:
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Write(data)
	}))
	defer srv.Close()
	cfg := SyncConfig{TargetDir: t.TempDir(), RepoURL: srv.URL, SyncType: "zipfile", RepositoryName: "demo"}
	portage := func(want string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), python, "-B", "-c", script, cfg.TargetDir, cfg.RepoURL, want)
		cmd.Env = append(os.Environ(), "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 77 {
			t.Skip("Portage zipfile module unavailable")
		}
		if err != nil {
			t.Fatalf("Portage zipfile: %v: %s", err, out)
		}
	}
	portage("first")
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	portage("second")
}

func TestBuiltInSnapshotCodecsWithoutHelpers(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	raw := makeOverlay(t, "tarball", overlayFiles("repo/", "1"))
	for _, codec := range []string{"gzip", "bzip2", "zstd"} {
		t.Run(codec, func(t *testing.T) {
			var buf bytes.Buffer
			var w io.WriteCloser
			var err error
			switch codec {
			case "gzip":
				w = gzip.NewWriter(&buf)
			case "bzip2":
				w, err = bzip2.NewWriter(&buf, nil)
			case "zstd":
				w, err = zstd.NewWriter(&buf)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(raw); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			cfg := archiveConfig(t, "tarball", buf.Bytes())
			if err := Sync(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(cfg.TargetDir, "profiles/repo_name")); err != nil || string(data) != "demo\n" {
				t.Fatalf("repo name: %q, %v", data, err)
			}
			bad := archiveConfig(t, "tarball", buf.Bytes()[:buf.Len()-1])
			if err := Sync(t.Context(), bad); err == nil {
				t.Fatal("accepted truncated snapshot")
			}
			if _, err := os.Stat(bad.TargetDir); !os.IsNotExist(err) {
				t.Fatalf("published invalid snapshot: %v", err)
			}
		})
	}
}
