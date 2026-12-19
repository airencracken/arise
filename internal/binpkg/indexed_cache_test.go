package binpkg

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/airencracken/arise/internal/testgpg"
)

func TestIndexedCacheReuse(t *testing.T) {
	for _, name := range []string{"nested/demo-1.gpkg.tar", "demo-1.tbz2"} {
		t.Run(name, func(t *testing.T) {
			host, cache := t.TempDir(), t.TempDir()
			meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte("demo-1"), "SLOT": []byte("0"), "EAPI": []byte("8")}
			path := filepath.Join(host, name)
			if IsGPKG(path) {
				if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
					t.Fatal(err)
				}
			} else {
				fields := map[string]string{}
				for k, v := range meta {
					fields[k] = string(v)
				}
				if err := os.WriteFile(path, append([]byte("payload"), buildXPAKMetadata(fields)...), 0644); err != nil {
					t.Fatal(err)
				}
			}
			info, err := ReadInfo(path)
			if err != nil {
				t.Fatal(err)
			}
			entry, err := NewPackageIndexEntry(path, host, info, meta)
			if err != nil {
				t.Fatal(err)
			}
			var requests atomic.Int32
			files := http.FileServer(http.Dir(host))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				files.ServeHTTP(w, r)
			}))
			defer server.Close()
			dest := filepath.Join(cache, name)
			acquire := func(entry PackageIndexEntry, want int32) {
				t.Helper()
				got, err := AcquireIndexedPackage(t.Context(), server.URL, cache, entry, SignaturePolicy(false, ""))
				if err != nil || got != dest || requests.Load() != want {
					t.Fatalf("acquired %q after %d requests, want %d: %v", got, requests.Load(), want, err)
				}
			}
			acquire(entry, 1)
			before, err := os.Stat(dest)
			if err != nil {
				t.Fatal(err)
			}
			acquire(entry, 1)
			for _, omit := range []string{"BLAKE2B", "SHA512"} {
				one := cloneStringMap(entry)
				delete(one, omit)
				acquire(one, 1)
			}
			if after, err := os.Stat(dest); err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("cache hit republished the archive", err)
			}
			for _, key := range []string{"BLAKE2B", "SHA512", "RDEPEND"} {
				bad := cloneStringMap(entry)
				bad[key] = strings.Repeat("f", 128)
				if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, bad, SignaturePolicy(false, "")); err == nil {
					t.Fatal("ignored mismatching", key)
				}
				if after, err := os.Stat(dest); err != nil || !os.SameFile(before, after) {
					t.Fatal("failed verification replaced the cache", err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := AcquireIndexedPackage(ctx, server.URL, cache, entry, SignaturePolicy(false, "")); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			original, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			wrong := bytes.Clone(original)
			// Alter only the tar padding or XPAK payload. Package metadata
			// still parses and the size and mtime remain unchanged.
			if IsGPKG(path) {
				wrong[len(wrong)-1] ^= 1
			} else {
				wrong[0] ^= 1
			}
			preview, err := VerifiedCachedPackage(t.Context(), cache, entry, SignaturePolicy(false, ""))
			if err != nil || preview == nil || preview.Path != dest {
				t.Fatalf("preview: %v %v", preview, err)
			}
			if err := os.WriteFile(dest, wrong, 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(dest, before.ModTime(), before.ModTime()); err != nil {
				t.Fatal(err)
			}
			acquire(entry, requests.Load()+1)
			if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, original) {
				t.Fatal("stale cache not refreshed", err)
			}
			if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, entry, SignaturePolicy(true, "")); err == nil {
				t.Fatal("unsigned cache hit bypassed signature policy")
			}
		})
	}
}

func TestIndexedCacheRejectsUnsafePaths(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	entry := PackageIndexEntry{"PATH": "cat/demo-1.gpkg.tar", "CPV": "cat/demo-1", "SLOT": "0", "EAPI": "8", "SIZE": "1024", "SHA512": strings.Repeat("a", 128)}
	policy := SignaturePolicy(false, "")
	if info, err := VerifiedCachedPackage(t.Context(), root, entry, policy); info != nil || err != nil {
		t.Fatalf("missing cache: %v %v", info, err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("preview created the cache", err)
	}
	for _, kind := range []string{"parent link", "file link", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			dir, path := filepath.Join(root, "cat"), filepath.Join(root, entry["PATH"])
			var err error
			if kind == "parent link" {
				err = os.Symlink(outside, dir)
			} else if err = os.Mkdir(dir, 0755); err == nil {
				if kind == "fifo" {
					err = syscall.Mkfifo(path, 0600)
				} else {
					err = os.Symlink(filepath.Join(outside, "missing"), path)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Error("unsafe path triggered an archive request")
			}))
			defer server.Close()
			if _, err := AcquireIndexedPackage(t.Context(), server.URL, root, entry, policy); err == nil {
				t.Fatal("accepted unsafe cache path")
			}
			if files, err := os.ReadDir(outside); err != nil || len(files) > 0 {
				t.Fatal(files, err)
			}
		})
	}
}

func TestIndexedCacheRechecksTrust(t *testing.T) {
	key := testgpg.New(t, "cached@example.invalid")
	cache := t.TempDir()
	path := filepath.Join(cache, "demo-1.gpkg.tar")
	meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte("demo-1"), "EAPI": []byte("8"), "SLOT": []byte("0")}
	if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: meta, SignManifest: key.Sign}); err != nil {
		t.Fatal(err)
	}
	info, err := ReadInfo(path)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := NewPackageIndexEntry(path, cache, info, meta)
	if err != nil {
		t.Fatal(err)
	}
	keyring := filepath.Join(t.TempDir(), "trusted.gpg")
	policy := SignaturePolicy(true, keyring)
	for i, pub := range [][]byte{key.Public, testgpg.New(t, "other@example.invalid").Public} {
		if err := os.WriteFile(keyring, pub, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := AcquireIndexedPackage(t.Context(), ":no-network", cache, entry, policy)
		if i == 0 && (err != nil || got != path) || i == 1 && (err == nil || !strings.Contains(err.Error(), "gpgv")) {
			t.Fatalf("key %d: %q %v", i, got, err)
		}
	}
	if err := os.WriteFile(keyring, key.Public, 0600); err != nil {
		t.Fatal(err)
	}
	verify := policy.VerifyManifest
	policy.VerifyManifest = func(ctx context.Context, data []byte) ([]byte, error) {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
		return verify(ctx, data)
	}
	if _, err := AcquireIndexedPackage(t.Context(), ":no-network", cache, entry, policy); err == nil || !strings.Contains(err.Error(), "changed during verification") {
		t.Fatalf("cache path replaced during verification: %v", err)
	}
}
