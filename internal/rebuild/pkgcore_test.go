package rebuild

import (
	"bytes"
	"testing"

	"github.com/airencracken/arise/internal/phaseproto"
)

func TestPkgcoreTemporaryDirectory(t *testing.T) {
	// pkgcore supplies a read-only T before sourcing installed state.
	state, err := savedProtocolEnvironment(phaseproto.Request{
		TempDir: "/old/build/temp", Env: map[string]string{"T": "/ambient/temp", "TEST": "keep"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(state, []byte("export T=")) || !bytes.Contains(state, []byte("export TEST='keep'")) {
		t.Fatalf("unexpected installed environment:\n%s", state)
	}
}
