package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func addDoctorRecord(t *testing.T, root, cpv, slot string, fields map[string]string) {
	t.Helper()
	dir := filepath.Join(root, cpv)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fields["SLOT"], fields["CONTENTS"], fields["EAPI"], fields["repository"] = slot, "", "8", "test"
	for key, value := range fields {
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDoctorDependenciesOffline(t *testing.T) {
	root := t.TempDir()
	addDoctorRecord(t, root, "dev-db/sqlite-3", "3", map[string]string{})
	addDoctorRecord(t, root, "cat/lib-4", "0/4", map[string]string{})
	addDoctorRecord(t, root, "cat/good-1", "0", map[string]string{"BDEPEND": "cat/compiler", "RDEPEND": "dev-db/sqlite:3/3= || ( cat/lib dev-db/sqlite )"})
	addDoctorRecord(t, root, "cat/client-1", "2", map[string]string{"RDEPEND": "cat/lib:0/3= cat/lib:0/3=", "PDEPEND": "missing? ( cat/gone )"})
	addDoctorRecord(t, root, "cat/other-1", "1", map[string]string{"REQUIRED_USE": "${PYTHON_REQUIRED_USE}"})
	r, err := diagnoseDependencies(t.Context(), root, nil)
	if err != nil || r.Before != 2 || !reflect.DeepEqual(r.Owners, []string{"cat/client-1", "cat/other-1"}) {
		t.Fatalf("report=%+v err=%v", r, err)
	}
	if err := r.suggest(func(target string) (bool, error) { return target == "cat/client:2", nil }); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeDependencyReport(&out, r, false); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"cat/lib-4:0/4", "cat/lib:0/3=", "--pretend --oneshot --complete-graph cat/client:2", "No visible same-slot source for cat/other-1", "invalid-required-use"} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("missing %q in %s", text, out.String())
		}
	}
	r, err = diagnoseDependencies(t.Context(), root, []string{"dev-db/sqlite-3"})
	if err != nil || len(r.Findings) != 3 {
		t.Fatalf("simulation=%+v err=%v", r, err)
	}
	out.Reset()
	if err := writeDependencyReport(&out, r, true); err != nil {
		t.Fatal(err)
	}
	var decoded dependencyReport
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil || decoded.Schema != 1 || len(decoded.Without) != 1 {
		t.Fatalf("%s: %v", out.String(), err)
	}
	for _, f := range decoded.Findings {
		if f.Introduced != (f.Package == "cat/good-1") {
			t.Errorf("wrong impact %+v", f)
		}
	}
	r, err = diagnoseDependencies(t.Context(), root, []string{"cat/client-1", "cat/other-1"})
	if err != nil || len(r.Findings) != 0 || r.Before != 2 || r.Records != 5 {
		t.Fatalf("simulation=%+v err=%v", r, err)
	}
	for _, target := range [][]string{{"cat/missing-1"}, {"cat/lib"}, {"cat/good-1", "cat/good-1"}} {
		if _, err := diagnoseDependencies(t.Context(), root, target); err == nil {
			t.Errorf("accepted %v", target)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "cat/interrupted-1"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := diagnoseDependencies(t.Context(), root, nil); err == nil || !strings.Contains(err.Error(), "doctor vdb") {
		t.Fatalf("incomplete records accepted: %v", err)
	}
}
