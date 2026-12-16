package recoveryset

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	installed "github.com/airencracken/arise/internal/vdb"
)

// Addition records a planned install into a previously empty slot. Only a
// matching post-commit receipt makes it eligible for a removal preview.
type Addition struct {
	CPV        string `json:"cpv"`
	Slot       string `json:"slot"`
	Repository string `json:"repository,omitempty"`
}

type AdditionReview struct {
	Addition
	Status string `json:"status"`
}

func (a Addition) parse() (*atom.Atom, error) {
	parsed, err := atom.Parse("=" + a.CPV + ":" + a.Slot)
	if err != nil || parsed.Version == nil || parsed.CPV() != a.CPV || parsed.Slot == "" || parsed.Slot != a.Slot || strings.ContainsAny(a.CPV, "\r\n\x00") {
		return nil, fmt.Errorf("recovery set: invalid addition %q slot %q", a.CPV, a.Slot)
	}
	return parsed, nil
}

func validateAdditions(list []Addition, vdb string) error {
	seen := map[string]bool{}
	for _, a := range list {
		parsed, err := a.parse()
		if err != nil {
			return err
		}
		if seen[a.CPV] {
			return fmt.Errorf("recovery set: duplicate addition %s", a.CPV)
		}
		seen[a.CPV] = true
		if vdb != "" {
			path, err := restoreReplacement(vdb, parsed.Category, parsed.Package, a.Slot, filepath.Join(vdb, a.CPV))
			if err != nil {
				return err
			}
			if path != "" {
				return fmt.Errorf("recovery set: planned addition %s would replace %s", a.CPV, path)
			}
		}
	}
	return nil
}

type receipt struct {
	Digest    string `json:"vdb_sha256"`
	Signature []byte `json:"signature"`
}

func receiptPath(set, cpv string) string {
	return filepath.Join(set, fmt.Sprintf("commit-%x.json", sha256.Sum256([]byte(cpv))))
}

func (r receipt) message(m *Manifest, cpv string) []byte {
	return []byte("arise-addition-v1\x00" + m.Signature + "\x00" + cpv + "\x00" + r.Digest)
}

// RecordAddition is called from the serialized commit callback. A resume
// can introduce actions outside the original plan. Never attribute those
// actions to a set that didn't declare them before mutation.
func RecordAddition(set, vdb string, action Addition) error {
	m, err := readSignedManifest(set)
	if err != nil {
		return err
	}
	for _, a := range m.Additions {
		if a != action {
			continue
		}
		entry := filepath.Join(vdb, a.CPV)
		if err := installed.RequireKnownEAPI(entry); err != nil {
			return err
		}
		slot, err := os.ReadFile(filepath.Join(entry, "SLOT"))
		if err != nil {
			return err
		}
		if strings.SplitN(strings.TrimSpace(string(slot)), "/", 2)[0] != a.Slot {
			return fmt.Errorf("committed slot differs for %s", a.CPV)
		}
		if a.Repository != "" {
			repo, err := os.ReadFile(filepath.Join(entry, "repository"))
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(repo)) != a.Repository {
				return fmt.Errorf("committed repository differs for %s", a.CPV)
			}
		}
		digest, err := binpkg.InstalledRecordSHA256(entry)
		if err != nil {
			return err
		}
		key, pub, err := loadOrCreateStoreSigner(filepath.Dir(filepath.Dir(set)))
		if err != nil {
			return err
		}
		if base64.StdEncoding.EncodeToString(pub) != m.SignerPublicKey {
			return fmt.Errorf("recovery set: signing key changed")
		}
		r := receipt{Digest: digest}
		r.Signature = ed25519.Sign(key, r.message(m, a.CPV))
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		// A torn or duplicate receipt cannot authorize a review. Never overwrite
		// the original evidence with a later rebuild of the same version.
		if err := writeDurableFile(receiptPath(set, a.CPV), data); err != nil {
			return err
		}
		return syncDirectory(set)
	}
	return nil
}

func reviewAddition(set, vdb string, m *Manifest, a Addition) (string, error) {
	data, err := os.ReadFile(receiptPath(set, a.CPV))
	if os.IsNotExist(err) {
		return "unconfirmed", nil
	}
	if err != nil {
		return "", err
	}
	var r receipt
	pub, err := base64.StdEncoding.DecodeString(m.SignerPublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize || json.Unmarshal(data, &r) != nil || !ed25519.Verify(pub, r.message(m, a.CPV), r.Signature) {
		return "", fmt.Errorf("recovery set: invalid commit receipt for %s", a.CPV)
	}
	path := filepath.Join(vdb, a.CPV)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "absent", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("recovery set: invalid installed record %s", a.CPV)
	}
	if err := installed.RequireKnownEAPI(path); err != nil {
		return "", err
	}
	digest, err := binpkg.InstalledRecordSHA256(path)
	if err != nil {
		return "", err
	}
	if digest != r.Digest {
		return "changed", nil
	}
	return "matched", nil
}
