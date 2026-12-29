package sync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

const maxSignatureBytes = 64 << 10

// ArchiveOptions describes a locally trusted key and optional snapshot cache.
type ArchiveOptions struct {
	KeyPath       string
	SignatureURI  string
	DistDir       string
	KeepSnapshots bool
	keys          openpgp.EntityList // pinned for the duration of one sync
}

func verifyDirectArchive(ctx context.Context, cfg SyncConfig, archive string) error {
	uri := cfg.Archive.SignatureURI
	if uri == "" {
		u, err := url.Parse(cfg.RepoURL)
		if err != nil {
			return err
		}
		u.Path += ".asc"
		if u.RawPath != "" {
			u.RawPath += ".asc"
		}
		uri = u.String()
	}
	cfg.RepoURL = uri
	sig := archive + ".sig"
	if _, _, err := downloadArchive(ctx, cfg, sig, "", maxSignatureBytes); err != nil {
		return fmt.Errorf("sync: fetch detached signature: %w", err)
	}
	return verifyArchive(ctx, cfg, archive, sig)
}

func archiveKeys(cfg SyncConfig) (openpgp.EntityList, error) {
	path := cfg.Archive.KeyPath
	if !filepath.IsAbs(path) {
		return nil, errors.New("set sync-openpgp-key-path to an absolute local public key path")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if dir, err := filepath.EvalSymlinks(cfg.TargetDir); err == nil {
		dir, err = filepath.Abs(dir)
		if err != nil || strings.HasPrefix(path, dir+"/") {
			return nil, errors.New("store the trusted key outside the repository")
		}
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4<<20 {
		return nil, errors.New("expected a regular public key file of at most 4 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) {
		return openpgp.ReadArmoredKeyRing(bytes.NewReader(data))
	}
	return openpgp.ReadKeyRing(bytes.NewReader(data))
}

// Verify the exact bytes in the private staging directory. Never import keys
// from the mirror, consult the user's keyring or canonicalize line endings.
func verifyArchive(ctx context.Context, cfg SyncConfig, archive, signature string) error {
	cfg.progress("verify", "Verifying detached OpenPGP signature")
	sig, err := os.ReadFile(signature)
	if err != nil {
		return err
	}
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	verify := openpgp.VerifyDetachedSignature
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN PGP SIGNATURE-----")) {
		verify = openpgp.VerifyArmoredDetachedSignature
	}
	verified, signer, err := verify(cfg.Archive.keys, archiveReader{ctx, file}, bytes.NewReader(sig), nil)
	if err != nil {
		return fmt.Errorf("sync: OpenPGP signature rejected: %w", err)
	}
	if verified.SigType != packet.SigTypeBinary {
		return errors.New("sync: archive requires a binary-document signature")
	}
	fmt.Fprintf(cfg.Output, "Verified OpenPGP signature from %X\n", signer.PrimaryKey.Fingerprint)
	return nil
}
