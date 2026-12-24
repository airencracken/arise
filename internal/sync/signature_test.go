package sync

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

func signingKey(t *testing.T, armored bool) (*openpgp.Entity, string) {
	t.Helper()
	key, err := openpgp.NewEntity("Local mirror", "", "mirror@example.invalid", &packet.Config{Algorithm: packet.PubKeyAlgoEdDSA, Curve: packet.Curve25519})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if armored {
		w, err := armor.Encode(&buf, openpgp.PublicKeyType, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := key.Serialize(w); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	} else if err := key.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "trusted.key")
	writeSyncFixture(t, path, buf.Bytes())
	return key, path
}

func writeSyncFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func detachedSignature(t *testing.T, key *openpgp.Entity, data []byte, armored bool) []byte {
	t.Helper()
	var sig bytes.Buffer
	var err error
	if armored {
		err = openpgp.ArmoredDetachSign(&sig, []*openpgp.Entity{key}, bytes.NewReader(data), nil)
	} else {
		err = openpgp.DetachSign(&sig, []*openpgp.Entity{key}, bytes.NewReader(data), nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return sig.Bytes()
}

func TestSignedArchiveSync(t *testing.T) {
	for _, kind := range []string{"zipfile", "tarball"} {
		t.Run(kind, func(t *testing.T) {
			payload := makeOverlay(t, kind, overlayFiles("", "1"))
			cfg := archiveConfig(t, kind, payload)
			key, path := signingKey(t, kind == "zipfile")
			cfg.Archive.KeyPath = path
			u, err := url.Parse(cfg.RepoURL)
			if err != nil {
				t.Fatal(err)
			}
			signature := u.Path + ".asc"
			if kind == "tarball" {
				signature = u.Path + ".sig"
				cfg.Archive.SignatureURI = cfg.RepoURL + ".sig"
			}
			if err := Sync(t.Context(), cfg); err == nil {
				t.Fatal("accepted missing signature")
			}
			writeSyncFixture(t, signature, detachedSignature(t, key, payload, kind == "zipfile"))
			if err := Sync(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			old, err := os.Stat(cfg.TargetDir)
			if err != nil {
				t.Fatal(err)
			}
			payload = makeOverlay(t, kind, overlayFiles("", "2"))
			writeSyncFixture(t, u.Path, payload)
			if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "signature") {
				t.Fatalf("tampered archive: %v", err)
			}
			other, _ := signingKey(t, false)
			writeSyncFixture(t, signature, detachedSignature(t, other, payload, false))
			if err := Sync(t.Context(), cfg); err == nil {
				t.Fatal("accepted untrusted signer")
			}
			if current, err := os.Stat(cfg.TargetDir); err != nil || !os.SameFile(old, current) {
				t.Fatalf("replaced trusted tree: %v", err)
			}
		})
	}
}

// An unsigned checkout can have a valid Portage ETag. Enabling verification
// must fetch the payload again, even when the server would return a 304.
func TestSignedArchiveDoesNotTrustPriorETag(t *testing.T) {
	key, path := signingKey(t, true)
	data := makeOverlay(t, "zipfile", overlayFiles("", "1"))
	signature := detachedSignature(t, key, data, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("version") != "1" {
			http.Error(w, "query missing", 400)
			return
		}
		if r.Header.Get("If-None-Match") != "" {
			t.Error("conditional request with no signature proof")
			w.WriteHeader(304)
			return
		}
		switch r.URL.Path {
		case "/release.zip":
			w.Header().Set("ETag", `"version1"`)
			w.Write(data)
		case "/release.zip.asc":
			w.Write(signature)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := SyncConfig{TargetDir: t.TempDir(), SyncType: "zipfile", RepoURL: srv.URL + "/release.zip?version=1", RepositoryName: "demo"}
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	_, cfg.Archive.KeyPath = signingKey(t, true)
	if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("untrusted cached tree: %v", err)
	}
	cfg.Archive.KeyPath = path
	if err := Sync(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Archive.KeyPath = filepath.Join(cfg.TargetDir, "key")
	writeSyncFixture(t, cfg.Archive.KeyPath, []byte("untrusted"))
	if err := Sync(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("accepted repository-provided key: %v", err)
	}
}
