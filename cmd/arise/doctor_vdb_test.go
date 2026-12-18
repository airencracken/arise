package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/vdb"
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

func TestDoctorVDBReportsUnexpandedAndBrokenDependencies(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "llvm-core", "llvm-19.1.7")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"SLOT": "19/19.1", "EAPI": "8", "repository": "gentoo", "CONTENTS": "dir /usr\n",
		"REQUIRED_USE": "${PYTHON_REQUIRED_USE}", "BDEPEND": "\n  ${PYTHON_DEPS}", "DEPEND": "|| ( dev-lang/perl", "IDEPEND": "app-misc/tool:1/2=",
		"RDEPEND": "dev-libs/lib:0/1=\n\t${RDEPEND}", "PDEPEND": "llvm-core/llvm-toolchain-symlinks:${LLVM_MAJOR}"}
	for key, value := range files {
		if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := diagnoseVDB(t.Context(), root)
	if err != nil || r.Records != 1 || len(r.Findings) != 5 {
		t.Fatalf("invalid inventory: %+v %v", r, err)
	}
	for i, key := range []string{"BDEPEND", "DEPEND", "RDEPEND", "PDEPEND", "REQUIRED_USE"} {
		f := r.Findings[i]
		if f.Path != filepath.Join(dir, key) || f.Code != "invalid_dependency" || f.Message == "" {
			t.Fatalf("wrong finding %+v", f)
		}
		got, err := os.ReadFile(f.Path)
		if err != nil || string(got) != files[key] {
			t.Fatalf("changed %s: %q %v", key, got, err)
		}
	}
	if !strings.Contains(r.Findings[2].Message, "line 2") || !strings.Contains(r.Findings[3].Message, "LLVM_MAJOR") {
		t.Fatalf("missing context %+v", r.Findings)
	}
}

func TestVDBReportSeparatesDamageAndRebuilds(t *testing.T) {
	old := *verbose
	t.Cleanup(func() { *verbose = old })
	r := vdbReport{Schema: 1, Records: 1292, Findings: []vdbFinding{
		{"invalid_dependency", "/mnt/db/cat/one-1/DEPEND", "unexpanded dependency at line 1"},
		{"invalid_dependency", "/mnt/db/cat/two-1/PDEPEND", "bad alternative"},
		{"invalid_dependency", "/mnt/db/cat/one-1/RDEPEND", "unexpanded dependency at line 2"},
	}, Rebuilds: []string{"cat/old-1", "cat/other-1"}}
	render := func(detail, machine bool) string {
		*verbose = detail
		var out bytes.Buffer
		if err := writeVDBReport(&out, r, machine); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	summary := render(false, false)
	for _, want := range []string{"1,292 records", "3 invalid dependency fields in 2 packages", "DEPEND, RDEPEND", "2 rebuild candidates", "--verbose doctor vdb", "--from-repo"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("missing %q in %s", want, summary)
		}
	}
	if strings.Count(summary, "cat/one-1") != 1 || strings.Contains(summary, "cat/old-1") {
		t.Fatalf("noisy report: %s", summary)
	}
	detail := render(true, false)
	for _, want := range []string{"/mnt/db/cat/one-1/RDEPEND", "line 2", "cat/other-1"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("missing %q in %s", want, detail)
		}
	}
	want, err := json.Marshal(r)
	if err != nil || render(false, true) != string(want)+"\n" || render(true, true) != string(want)+"\n" {
		t.Fatal("machine report changed", err)
	}
	r.Findings = nil
	if got := render(false, false); !strings.Contains(got, "No invalid records") || strings.Contains(got, "--from-repo") {
		t.Fatalf("misleading rebuild-only report: %s", got)
	}
}

func TestPMSDoctorAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := t.TempDir()
			dir := filepath.Join(db, "cat", "probe-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{"SLOT": "0", "EAPI": api, "repository": "gentoo", "CONTENTS": "dir /usr\n",
				"DEPEND": "cat/lib:0/1=", "RDEPEND": "off?( cat/lib )", "PDEPEND": "cat/lib:0=", "BDEPEND": "=cat/lib-1.*"}
			for key, data := range files {
				if err := os.WriteFile(filepath.Join(dir, key), []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			report, err := diagnoseVDB(t.Context(), db)
			if err != nil || report.Records != 1 || len(report.Findings) != 3 {
				t.Fatalf("diagnose: %+v, %v", report, err)
			}
			for i, key := range []string{"BDEPEND", "RDEPEND", "PDEPEND"} {
				got := report.Findings[i]
				if got.Code != "invalid_dependency" || got.Path != filepath.Join(dir, key) {
					t.Errorf("want %s, got %+v", key, got)
				}
				if data, err := os.ReadFile(got.Path); err != nil || string(data) != files[key] {
					t.Errorf("changed %s: %s, %v", key, data, err)
				}
			}
		})
	}
}

func TestVDBValidationRetainsInventoryOrder(t *testing.T) {
	old := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(old)
	var pkgs []vdb.Package
	for i := range 73 {
		pkgs = append(pkgs, vdb.Package{Category: "cat", Package: fmt.Sprintf("demo%d", i), Version: "1", EAPI: "8", PhaseEnvABI: "1",
			Depend: "${DEPEND}", Contents: strings.Repeat("dir /usr/bin\n", 2000/(i+1)) + "broken\n"})
	}
	serial, err := validateVDBRecords(t.Context(), "/vdb", pkgs)
	if err != nil || len(serial.Findings) != 2*len(pkgs) || len(serial.Rebuilds) != len(pkgs) {
		t.Fatalf("serial validation: %d findings, %d rebuilds, %v", len(serial.Findings), len(serial.Rebuilds), err)
	}
	runtime.GOMAXPROCS(6)
	got, err := validateVDBRecords(t.Context(), "/vdb", pkgs)
	if err != nil || !reflect.DeepEqual(got, serial) {
		t.Fatalf("parallel validation changed report: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if partial, err := validateVDBRecords(ctx, "/vdb", pkgs); !errors.Is(err, context.Canceled) || partial.Records != 0 {
		t.Fatalf("canceled validation returned %d records, %v", partial.Records, err)
	}
}
