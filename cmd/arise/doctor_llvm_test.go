package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorLLVMUsesRootAndReportsMissingBackends(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "var/db/pkg")
	write := func(name, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range map[string]string{"SLOT": "19/19.1", "USE": "llvm_targets_X86 llvm_targets_ARM", "CONTENTS": "dir /usr\n", "EAPI": "8", "repository": "gentoo"} {
		write(filepath.Join(db, "llvm-core/llvm-19.1.7", key), value)
	}
	header := filepath.Join(root, "usr/lib/llvm/19/include/llvm/Config/Targets.def")
	write(header, "#undef LLVM_TARGET\n")
	var out bytes.Buffer
	if code := runLLVMDoctor(&out, root, db, true); code != 1 {
		t.Fatalf("code %d: %s", code, out.String())
	}
	var report llvmReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || len(report.Findings) != 1 || len(report.Checked) != 1 || report.Findings[0].Path != "llvm-core/llvm-19.1.7" || !strings.Contains(report.Findings[0].Message, "no LLVM targets") {
		t.Fatalf("%+v, %v", report, err)
	}
	write(header, "LLVM_TARGET(X86)\n")
	out.Reset()
	if code := runLLVMDoctor(&out, root, db, false); code != 1 || !strings.Contains(out.String(), "ARM") {
		t.Fatalf("code %d: %s", code, out.String())
	}
	write(header, "LLVM_TARGET(X86)\nLLVM_TARGET(ARM)\n")
	out.Reset()
	if code := runLLVMDoctor(&out, root, db, true); code != 0 || !strings.Contains(out.String(), `"findings":[]`) {
		t.Fatalf("code %d: %s", code, out.String())
	}
}
