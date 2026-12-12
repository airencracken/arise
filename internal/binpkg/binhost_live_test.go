package binpkg

import (
	"crypto/sha512"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

// Point at an independently produced Packages file and matching downloaded
// archives. Never enable network access or change the real package cache.
func TestExternalBinhost(t *testing.T) {
	base := os.Getenv("ARISE_TEST_BINHOST")
	if base == "" {
		t.Skip("set ARISE_TEST_BINHOST to a directory with Packages and archives")
	}
	file, err := os.Open(filepath.Join(base, "Packages"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	idx, err := ParsePackagesIndex(file)
	if err != nil {
		t.Fatal(err)
	}
	n, checked := 0, 0
	for _, entry := range idx.Packages {
		info, err := PackageInfoFromIndex(entry, base)
		if err != nil {
			continue
		}
		n++
		if _, err := os.Stat(info.Path); os.IsNotExist(err) {
			continue
		}
		f, err := os.Open(info.Path)
		if err != nil {
			t.Fatal(err)
		}
		sha := sha512.New()
		blake, err := blake2b.New512(nil)
		if err != nil {
			t.Fatal(err)
		}
		size, err := io.Copy(io.MultiWriter(sha, blake), f)
		f.Close()
		if err != nil || size != info.Size {
			t.Fatalf("%s size %d: %v", info.Path, size, err)
		}
		for key, sum := range map[string][]byte{"SHA512": sha.Sum(nil), "BLAKE2B": blake.Sum(nil)} {
			if entry[key] != "" && !strings.EqualFold(entry[key], fmt.Sprintf("%x", sum)) {
				t.Fatalf("%s mismatch: %s", key, info.Path)
			}
		}
		if keyring := os.Getenv("ARISE_TEST_BINHOST_KEYRING"); keyring != "" {
			if _, err := ReadGPKGWithPolicy(t.Context(), info.Path, SignaturePolicy(true, keyring)); err != nil {
				t.Fatalf("verify external signature %s: %v", info.Path, err)
			}
		}
		got, err := ReadInfo(info.Path)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateIndexedArchive(got, entry); err != nil {
			t.Fatalf("%v: %+v vs %+v", err, got, info)
		}
		if info.SelectionSHA256() != got.SelectionSHA256() {
			t.Fatal("metadata fingerprint differs")
		}
		checked++
	}
	t.Logf("eligible metadata %d/%d, checked archives %d", n, len(idx.Packages), checked)
	if checked == 0 {
		t.Fatal("no matching archive checked")
	}
}
