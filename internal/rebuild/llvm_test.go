package rebuild

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
)

func TestBinaryLLVMRejectsMissingTargetBeforeMutation(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	path := filepath.Join(image, "usr/lib/llvm/19/include/llvm/Config/Targets.def")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("LLVM_TARGET(ARM)\n"), 0644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "llvm.gpkg.tar")
	metadata := map[string][]byte{"CATEGORY": []byte("llvm-core"), "PF": []byte("llvm-19.1.7"), "SLOT": []byte("19/19.1"), "EAPI": []byte("8"), "USE": []byte("llvm_targets_X86")}
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: archive, Basename: "llvm-19.1.7", ImageRoot: image, Metadata: metadata}); err != nil {
		t.Fatal(err)
	}
	cfg := &RebuildConfig{RootDir: filepath.Join(base, "root"), WorkDirBase: filepath.Join(base, "work"), BinaryPackagePath: archive,
		BeginMutation: func(context.Context) (func() error, error) {
			t.Fatal("entered mutation with inconsistent LLVM")
			return nil, nil
		}}
	if err := InstallBinaryPackage(t.Context(), "=llvm-core/llvm-19.1.7", cfg); err == nil || !strings.Contains(err.Error(), "X86") {
		t.Fatalf("expected missing X86, got %v", err)
	}
}

func TestLLVMSourceSelectionAndImageCheck(t *testing.T) {
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Portage sandbox unavailable")
	}
	for _, broken := range []bool{false, true} {
		t.Run(fmt.Sprintf("broken=%t", broken), func(t *testing.T) {
			base := t.TempDir()
			repo := filepath.Join(base, "repo")
			root := filepath.Join(base, "root")
			pkg := filepath.Join(repo, "llvm-core/llvm")
			cfg := &RebuildConfig{RepoDir: repo, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
				RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), DistfilesDir: filepath.Join(base, "dist"), WorkDirBase: filepath.Join(base, "work"), PhaseProtocol: true,
				SelectedSlot: "19/19.1", UseFlags: map[string]bool{"llvm_targets_X86": true, "llvm_targets_ARM": false}}
			for _, dir := range []string{filepath.Join(repo, "eclass"), pkg, cfg.VdbDir, cfg.DistfilesDir, cfg.WorkDirBase} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			body := `EAPI=8
SLOT="19/19.1"
IUSE="llvm_targets_X86 llvm_targets_ARM"
src_unpack() { mkdir -p "${S}" || die; }
src_configure() {
 [[ ${LLVM_TARGETS} == X86 ]] || die "unexpected LLVM_TARGETS"
 printf 'LLVM_TARGET(%s)\n' "${LLVM_TARGETS}" > Targets.def || die
}
src_install() { insinto /usr/lib/llvm/19/include/llvm/Config; doins Targets.def; }
`
			if broken {
				body = strings.Replace(body, "LLVM_TARGET(%s)", "/* lost %s */", 1)
			}
			if err := os.WriteFile(filepath.Join(pkg, "llvm-19.1.7.ebuild"), []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			err := RebuildPackage(t.Context(), "llvm-core/llvm-19.1.7", cfg)
			if broken {
				if err == nil || !strings.Contains(err.Error(), "no LLVM targets") {
					t.Fatalf("unexpected result: %v", err)
				}
				if _, err := os.Stat(filepath.Join(cfg.VdbDir, "llvm-core/llvm-19.1.7")); !os.IsNotExist(err) {
					t.Fatalf("VDB changed: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(root, "usr/lib/llvm/19/include/llvm/Config/Targets.def"))
			if err != nil || string(data) != "LLVM_TARGET(X86)\n" {
				t.Fatalf("header %q: %v", data, err)
			}
		})
	}
}
