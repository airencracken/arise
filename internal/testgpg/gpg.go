// Package testgpg creates ephemeral signing keys for binary package tests.
package testgpg

import (
	"bytes"
	"context"
	"os/exec"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
)

type Key struct {
	Public  []byte
	private *packet.PrivateKey
}

// New keeps the signing key in memory. Running gpg-agent inside src_test can
// write outside the build sandbox or exceed the Unix socket path limit.
// The production verifier still checks every signature with gpgv.
func New(t *testing.T, email string) Key {
	t.Helper()
	if _, err := exec.LookPath("gpgv"); err != nil {
		t.Skip("gpgv unavailable")
	}
	entity, err := openpgp.NewEntity("Arise test", "", email, &packet.Config{
		Algorithm: packet.PubKeyAlgoEdDSA,
		Curve:     packet.Curve25519,
	})
	if err != nil {
		t.Fatal(err)
	}
	var public bytes.Buffer
	if err := entity.Serialize(&public); err != nil {
		t.Fatal(err)
	}
	return Key{Public: public.Bytes(), private: entity.PrivateKey}
}

func (k Key) Sign(_ context.Context, data []byte) ([]byte, error) {
	var signed bytes.Buffer
	w, err := clearsign.Encode(&signed, k.private, nil)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return signed.Bytes(), nil
}
