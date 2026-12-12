package rebuild

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/dsnet/compress/bzip2"
)

func TestSignedBinaryHooks(t *testing.T) {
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
	name := "fixture@example.invalid"
	gpg(nil, "--quick-generate-key", name, "ed25519", "sign", "1d")
	keyring := filepath.Join(t.TempDir(), "trusted.gpg")
	if err := os.WriteFile(keyring, gpg(nil, "--export", name), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"success", "preinst", "postinst", "mismatch"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(t.TempDir(), "demo-1.gpkg.tar")
			cfg := &RebuildConfig{RootDir: root, RepoDir: t.TempDir(), VdbDir: filepath.Join(root, "var/db/pkg"), ConfigRoot: root, WorkDirBase: t.TempDir(), JournalDir: t.TempDir(), PhaseLogDir: t.TempDir(), PhaseProtocol: true, BinaryPackagePath: path, BinaryPackageTrustedKeyring: keyring}
			pre, post := "printf prepared > \"$D/witness\"", "cat \"$ROOT/witness\" > \"$ROOT/observed\""
			if tc == "preinst" {
				pre = "die preinst"
			}
			if tc == "postinst" {
				post = "die postinst"
			}
			state := phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + " pkg_preinst pkg_postinst\nEAPI=8\npkg_preinst ()\n{\n " + pre + "\n}\npkg_postinst ()\n{\n " + post + "\n}\n"
			var b bytes.Buffer
			w, err := bzip2.NewWriter(&b, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = w.Write([]byte(state)); err != nil {
				t.Fatal(err)
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-1"), "SLOT": []byte("0"), "EAPI": []byte("8"), "repository": []byte("test"), "ARISE_PHASE_ENV_ABI": []byte(portage.PhaseEnvironmentABI), "DEFINED_PHASES": []byte("preinst postinst"), "demo-1.ebuild": []byte("EAPI=8\nSLOT=0\n"), "environment.bz2": b.Bytes()}
			if tc == "mismatch" {
				meta["DEFINED_PHASES"] = []byte("preinst")
			}
			signer := func(_ context.Context, data []byte) ([]byte, error) {
				return gpg(data, "--local-user", name, "--armor", "--clearsign"), nil
			}
			if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: meta, SignManifest: signer}); err != nil {
				t.Fatal(err)
			}
			const target = "=app-misc/demo-1"
			if PreflightBinaryPackage(target, cfg) == nil {
				t.Fatal("hooks accepted without required signature policy")
			}
			cfg.BinaryPackageRequireSignature = true
			err = PreflightBinaryPackage(target, cfg)
			if tc == "mismatch" {
				if err == nil {
					t.Fatal("accepted undeclared postinst")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			err = InstallBinaryPackage(t.Context(), target, cfg)
			var committed *merge.PostCommitError
			if (err == nil) != (tc == "success") || errors.As(err, &committed) != (tc == "postinst") {
				t.Fatalf("install result %v", err)
			}
			for _, p := range []string{"witness", "var/db/pkg/app-misc/demo-1/CONTENTS"} {
				_, err = os.Stat(filepath.Join(root, p))
				if tc == "preinst" && !os.IsNotExist(err) || tc != "preinst" && err != nil {
					t.Fatalf("%s: %v", p, err)
				}
			}
			if tc == "success" {
				if data, err := os.ReadFile(filepath.Join(root, "observed")); err != nil || string(data) != "prepared" {
					t.Fatalf("postinst read %q %v", data, err)
				}
			}
		})
	}
}
