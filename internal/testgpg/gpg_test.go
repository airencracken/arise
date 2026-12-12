package testgpg_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/testgpg"
)

func TestSignInDeepPortageTempDir(t *testing.T) {
	temp := filepath.Join(t.TempDir(), strings.Repeat("portage-", 15))
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temp)
	t.Setenv("GNUPGHOME", filepath.Join(temp, "unused"))
	key := testgpg.New(t, "deep@example.invalid")
	keyring := filepath.Join(temp, "trusted.gpg")
	if err := os.WriteFile(keyring, key.Public, 0600); err != nil {
		t.Fatal(err)
	}
	payload := []byte("test payload\n")
	signed, err := key.Sign(t.Context(), payload)
	if err != nil {
		t.Fatal(err)
	}
	got, err := binpkg.GPGVManifestVerifier(keyring)(t.Context(), signed)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("verified payload = %q, err = %v", got, err)
	}
	if _, err := os.Stat(os.Getenv("GNUPGHOME")); !os.IsNotExist(err) {
		t.Fatalf("unexpected GnuPG home access: %v", err)
	}
}
