package llvmtargets

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDriverImports(t *testing.T) {
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "usr/lib/llvm/19/bin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	compile := func(source string, args ...string) {
		t.Helper()
		cmd := exec.Command(cc, append([]string{"-x", "c", "-"}, args...)...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(source)
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
	}
	compile("void LLVMInitializeX86TargetInfo(void){} void library(void){}", "-fPIC", "-shared", "-o", "libLLVM.so")
	for _, symbol := range []string{"library", "LLVMInitializeX86TargetInfo"} {
		compile("void "+symbol+"(void); int main(void){"+symbol+"(); return 0;}", "-L.", "-lLLVM", "-o", "clang-19")
		err := Check(root, "clang", "19", []string{"llvm_targets_X86"})
		if symbol == "library" && (err == nil || !strings.Contains(err.Error(), "no LLVM targets")) {
			t.Fatalf("targetless driver: %v", err)
		}
		if symbol != "library" && err != nil {
			t.Fatal(err)
		}
	}
}

func TestSelectionAndInspectionBoundaries(t *testing.T) {
	if err := ApplySelection(map[string]string{}, map[string]bool{"llvm_targets_X86": false}); err == nil {
		t.Fatal("accepted all targets disabled")
	}
	if err := ValidateImage(t.TempDir(), "llvm-core", "llvm", map[string]string{"PF": "llvm-19", "IUSE": "+llvm_targets_X86"}); err == nil || !strings.Contains(err.Error(), "no enabled") {
		t.Fatalf("missing target selection: %v", err)
	}
	root := t.TempDir()
	outside := t.TempDir()
	config := filepath.Join(outside, "lib/llvm/19/include/llvm/Config")
	if err := os.MkdirAll(config, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "Targets.def"), []byte("LLVM_TARGET(X86)\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "usr")); err != nil {
		t.Fatal(err)
	}
	if err := Check(root, "llvm", "19", nil); err == nil {
		t.Fatalf("escaping symlink: %v", err)
	}
	if err := Check(root, "llvm", "../19", nil); err == nil || !strings.Contains(err.Error(), "slot") {
		t.Fatalf("invalid slot: %v", err)
	}
}
