package rebuild

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/testgpg"
	"github.com/dsnet/compress/bzip2"
)

func TestSignedBinaryHooks(t *testing.T) {
	key := testgpg.New(t, "fixture@example.invalid")
	keyring := filepath.Join(t.TempDir(), "trusted.gpg")
	if err := os.WriteFile(keyring, key.Public, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []string{"success", "preinst", "postinst", "mismatch", "slot-move"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(t.TempDir(), "demo-1.gpkg.tar")
			cfg := &RebuildConfig{RootDir: root, RepoDir: t.TempDir(), VdbDir: filepath.Join(root, "var/db/pkg"), ConfigRoot: root, WorkDirBase: t.TempDir(), JournalDir: t.TempDir(), PhaseLogDir: t.TempDir(), PhaseProtocol: true, BinaryPackagePath: path, BinaryPackageTrustedKeyring: keyring}
			pre, post := "printf prepared > \"$D/witness\"", "cat \"$ROOT/witness\" > \"$ROOT/observed\""
			if tc == "success" {
				const check = `[[ $MERGE_TYPE == binary && ${REPLACING_VERSIONS-unset} == "" ]] || die wrong-mode
 `
				pre = check + "in_iuse cpu_disabled || die missing-domain\n " + pre
				post = check + "in_iuse cpu_disabled || die missing-domain\n " + post
			}
			if tc == "slot-move" {
				cfg.AllowLiveReplacement = true
				cfg.AlsoReplacesSlot = "1"
				for pf, slot := range map[string]string{"demo-1": "1", "demo-2": "0"} {
					dir := filepath.Join(cfg.VdbDir, "app-misc", pf)
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
					for name, data := range map[string]string{"SLOT": slot, "EAPI": "8", "CONTENTS": "", "DEFINED_PHASES": "-"} {
						if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
							t.Fatal(err)
						}
					}
				}
				const check = `[[ $MERGE_TYPE == binary && $REPLACING_VERSIONS == "1 2" ]] || die "wrong predecessors $REPLACING_VERSIONS"
 `
				pre, post = check+pre, check+post
			}
			if tc == "preinst" {
				pre = "die preinst"
			}
			if tc == "postinst" {
				post = "die postinst"
			}
			state := phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + " pkg_preinst pkg_postinst\nEAPI=8\nMERGE_TYPE=buildonly\nREPLACING_VERSIONS=stale\npkg_preinst ()\n{\n " + pre + "\n}\npkg_postinst ()\n{\n " + post + "\n}\n"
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
			if tc == "success" {
				meta["IUSE_EFFECTIVE"] = []byte("cpu_disabled")
			}
			if tc == "mismatch" {
				meta["DEFINED_PHASES"] = []byte("preinst")
			}

			if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: meta, SignManifest: key.Sign}); err != nil {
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
			cfg.OnPhaseStart = func(name string) { checkCompetingWriter(t, cfg.VdbDir, name) }
			err = InstallBinaryPackage(t.Context(), target, cfg)
			checkPhaseRelease(t, cfg.VdbDir)
			var committed *merge.PostCommitError
			if (err == nil) != (tc == "success" || tc == "slot-move") || errors.As(err, &committed) != (tc == "postinst") {
				t.Fatalf("install result %v", err)
			}
			for _, p := range []string{"witness", "var/db/pkg/app-misc/demo-1/CONTENTS"} {
				_, err = os.Stat(filepath.Join(root, p))
				if tc == "preinst" && !os.IsNotExist(err) || tc != "preinst" && err != nil {
					t.Fatalf("%s: %v", p, err)
				}
			}
			if tc == "slot-move" {
				if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/demo-2")); !os.IsNotExist(err) {
					t.Errorf("obsolete record: %v", err)
				}
				if data, err := os.ReadFile(filepath.Join(root, "observed")); err != nil || string(data) != "prepared" {
					t.Errorf("postinst %q %v", data, err)
				}
			}
			if tc == "success" {
				if data, err := os.ReadFile(filepath.Join(cfg.VdbDir, "app-misc/demo-1/IUSE_EFFECTIVE")); err != nil || string(bytes.TrimSpace(data)) != "cpu_disabled" {
					t.Fatalf("installed IUSE_EFFECTIVE %q %v", data, err)
				}
				if data, err := os.ReadFile(filepath.Join(root, "observed")); err != nil || string(data) != "prepared" {
					t.Fatalf("postinst read %q %v", data, err)
				}
			}
		})
	}
}
