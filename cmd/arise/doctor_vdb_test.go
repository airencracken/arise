package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorVDBWithoutRepositoryOrIndex(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"missing-1", "healthy-1", "broken-1"} {
		dir := filepath.Join(root, "cat", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for key, value := range map[string]string{"SLOT": "0", "EAPI": "8", "repository": "gentoo", "CONTENTS": "dir /a b\n"} {
			if key == "CONTENTS" && name == "missing-1" {
				continue
			}
			if key == "CONTENTS" && name == "broken-1" {
				value += "obj /incomplete\n"
			}
			if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	r, err := diagnoseVDB(t.Context(), root)
	if err != nil || r.Records != 2 || len(r.Findings) != 2 || r.Findings[0].Code != "interrupted_record" || r.Findings[1].Code != "invalid_contents" {
		t.Fatalf("%+v %v", r, err)
	}
	var out bytes.Buffer
	if err := writeVDBReport(&out, r, true); err != nil || !json.Valid(out.Bytes()) {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := writeVDBReport(&out, r, false); err != nil || !strings.Contains(out.String(), "maintain merges --check") {
		t.Fatal(out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(root, "cat/missing-1/CONTENTS")); !os.IsNotExist(err) {
		t.Fatal("doctor modified incomplete record")
	}
}
