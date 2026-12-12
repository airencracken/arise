package binpkg

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Real detached trust roots, a clear-signed Manifest and an HTTP Packages
// index. Never use a developer's keyring or require a public binhost.
func TestSignedBinhostRotationAndCancelledPeer(t *testing.T) {
	for _, tool := range []string{"gpg", "gpgv", "gpgconf"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	home, err := os.MkdirTemp("", "gpg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "gpg-agent").Run()
		os.RemoveAll(home)
	})
	gpg := func(input []byte, args ...string) []byte {
		cmd := exec.CommandContext(t.Context(), "gpg", append([]string{"--homedir", home, "--batch", "--no-options", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("gpg: %s %v", stderr.String(), err)
		}
		return out
	}
	host, cache := t.TempDir(), t.TempDir()
	keyring := filepath.Join(t.TempDir(), "trusted.gpg")
	path := filepath.Join(host, "demo-1.gpkg.tar")
	metadata := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-1"), "SLOT": []byte("0"), "EAPI": []byte("8"), "RDEPEND": []byte("dev-libs/foo")}
	server := httptest.NewServer(http.FileServer(http.Dir(host)))
	defer server.Close()
	policy := SignaturePolicy(true, keyring)
	var previous []byte
	for _, name := range []string{"first@example.invalid", "second@example.invalid"} {
		gpg(nil, "--quick-generate-key", name, "ed25519", "sign", "1d")
		signer := func(_ context.Context, data []byte) ([]byte, error) {
			return gpg(data, "--local-user", name, "--armor", "--clearsign"), nil
		}
		if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: metadata, SignManifest: signer}); err != nil {
			t.Fatal(err)
		}
		info, err := ReadInfo(path)
		if err != nil {
			t.Fatal(err)
		}
		entry, err := NewPackageIndexEntry(path, host, info, metadata)
		if err != nil {
			t.Fatal(err)
		}
		if err := WritePackagesIndex(filepath.Join(host, "Packages"), &PackagesIndex{Packages: []PackageIndexEntry{entry}}, time.Now()); err != nil {
			t.Fatal(err)
		}
		index, err := FetchBinhostIndex(t.Context(), server.URL)
		if err != nil || len(index.Packages) != 1 {
			t.Fatalf("index: %v %v", index, err)
		}
		entry = index.Packages[0]
		dest := filepath.Join(cache, entry["PATH"])
		if previous != nil {
			if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, entry, policy); err == nil {
				t.Fatal("old key accepted rotated signature")
			}
			if data, err := os.ReadFile(dest); err != nil || !bytes.Equal(data, previous) {
				t.Fatal("lost trusted instance")
			}
		}
		if err := os.WriteFile(keyring, gpg(nil, "--export", name), 0600); err != nil {
			t.Fatal(err)
		}
		started := make(chan struct{})
		server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("partial"))
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
		}))
		defer server2.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := AcquireIndexedPackage(ctx, server2.URL, cache, entry, policy); done <- err }()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, entry, policy); err != nil {
			t.Fatal(err)
		}
		cancel()
		if err := <-done; err == nil {
			t.Fatal("cancelled download reported success")
		}
		previous, err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(dest); err != nil || !bytes.Equal(data, previous) {
			t.Fatal("lost verified download")
		}
		if files, err := os.ReadDir(cache); err != nil || len(files) != 1 {
			t.Fatalf("staging leaked: %v %v", files, err)
		}
	}
}
