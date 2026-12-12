package testgpg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSignInDeepPortageTempDir(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux agent socket path")
	}
	temp := filepath.Join(t.TempDir(), strings.Repeat("portage-", 15))
	if err := os.Mkdir(temp, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", temp)
	gpg := New(t)
	gpg(nil, "--quick-generate-key", "deep@example.invalid", "ed25519", "sign", "1d")
	if sig := gpg([]byte("test payload"), "--detach-sign"); len(sig) == 0 {
		t.Fatal("missing signature")
	}
}
