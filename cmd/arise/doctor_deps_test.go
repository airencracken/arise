package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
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
	r, err := diagnoseDependencies(t.Context(), root, nil, nil)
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
	r, err = diagnoseDependencies(t.Context(), root, []string{"dev-db/sqlite-3"}, nil)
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
	r, err = diagnoseDependencies(t.Context(), root, []string{"cat/client-1", "cat/other-1"}, nil)
	if err != nil || len(r.Findings) != 0 || r.Before != 2 || r.Records != 5 {
		t.Fatalf("simulation=%+v err=%v", r, err)
	}
	for _, target := range [][]string{{"cat/missing-1"}, {"cat/lib"}, {"cat/good-1", "cat/good-1"}} {
		if _, err := diagnoseDependencies(t.Context(), root, target, nil); err == nil {
			t.Errorf("accepted %v", target)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "cat/interrupted-1"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := diagnoseDependencies(t.Context(), root, nil, nil); err == nil || !strings.Contains(err.Error(), "doctor vdb") {
		t.Fatalf("incomplete records accepted: %v", err)
	}
}

func TestDoctorInstalledConstraints(t *testing.T) {
	root := t.TempDir()
	addDoctorRecord(t, root, "cat/valid-1", "0", map[string]string{"IUSE": "ssl", "USE": "", "IUSE_EFFECTIVE": "implicit ssl", "REQUIRED_USE": "ssl? ( implicit )"})
	addDoctorRecord(t, root, "cat/stale-1", "0", map[string]string{"IUSE": "ssl", "USE": "", "IUSE_EFFECTIVE": "", "REQUIRED_USE": "ssl? ( implicit )"})
	addDoctorRecord(t, root, "cat/unknown-1", "0", map[string]string{"IUSE": "ssl", "IUSE_EFFECTIVE": "ssl", "REQUIRED_USE": "!ssl"})
	addDoctorRecord(t, root, "cat/legacy-1", "0", map[string]string{"IUSE": "ssl", "USE": "", "REQUIRED_USE": "ssl? ( implicit )"})
	report, err := diagnoseDependencies(t.Context(), root, nil, nil)
	if err != nil || report.Before != 2 || !reflect.DeepEqual(report.Owners, []string{"cat/stale-1", "cat/unknown-1"}) {
		t.Fatalf("offline report=%+v err=%v", report, err)
	}
	for _, machine := range []bool{false, true} {
		var out bytes.Buffer
		if err := writeDependencyReport(&out, report, machine); err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{"implicit", "IUSE_EFFECTIVE", "missing USE"} {
			if !strings.Contains(out.String(), msg) {
				t.Errorf("missing %q in %s", msg, out.String())
			}
		}
	}
	for _, implicit := range []string{"", "implicit"} {
		cfg := &portage.Config{MakeConf: map[string]string{"IUSE_IMPLICIT": implicit}}
		suggest, err := diagnoseDependencies(t.Context(), root, nil, cfg)
		want := []string{"cat/stale-1", "cat/unknown-1"}
		if implicit == "" {
			want = append([]string{"cat/legacy-1"}, want...)
		}
		if err != nil || !reflect.DeepEqual(suggest.Owners, want) {
			t.Fatalf("profile %q: report=%+v err=%v", implicit, suggest, err)
		}
	}
	report, err = diagnoseDependencies(t.Context(), root, []string{"cat/unknown-1"}, nil)
	if err != nil || report.Before != 2 || len(report.Findings) != 1 || report.Findings[0].Introduced {
		t.Fatalf("simulation=%+v err=%v", report, err)
	}
}

func TestDoctorGroupsUndeclaredProviderFlags(t *testing.T) {
	root := t.TempDir()
	for _, version := range []string{"1", "2"} {
		addDoctorRecord(t, root, "cat/lib-"+version, version, map[string]string{"IUSE": "debug", "USE": "ssl extra unrelated"})
	}
	addDoctorRecord(t, root, "cat/client-1", "0", map[string]string{
		"USE": "extra", "RDEPEND": "cat/lib:1[ssl] cat/lib:1[extra(-)?,other(-)?] cat/lib:2[ssl,debug] cat/lib:1[ssl(+)]",
	})
	addDoctorRecord(t, root, "cat/second-1", "0", map[string]string{"RDEPEND": "=cat/lib-1[ssl]"})
	check := func(without []string, count int) {
		t.Helper()
		r, err := diagnoseDependencies(t.Context(), root, without, nil)
		if err != nil || len(r.Findings) != 4+len(without) {
			t.Fatalf("findings %+v, %v", r, err)
		}
		var out bytes.Buffer
		if err := writeDependencyReport(&out, r, true); err != nil {
			t.Fatal(err)
		}
		var result struct {
			Gaps []struct {
				Provider  string
				Flags     []string
				Consumers []string
				Findings  int
			} `json:"provider_flag_gaps"`
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result.Gaps) != count {
			t.Fatalf("unexpected gaps %s: %v", out.String(), err)
		}
		if count == 0 {
			return
		}
		g := result.Gaps[0]
		if g.Provider != "cat/lib-1" || g.Findings != 3 || strings.Join(g.Flags, " ") != "extra ssl" || strings.Join(g.Consumers, " ") != "cat/client-1 cat/second-1" {
			t.Fatalf("bad group %+v", g)
		}
		out.Reset()
		if err := writeDependencyReport(&out, r, false); err != nil || !strings.Contains(out.String(), "cat/lib-1") || !strings.Contains(out.String(), "3 findings") || !strings.Contains(out.String(), "IUSE") {
			t.Fatalf("missing explanation %q, %v", out.String(), err)
		}
	}
	check(nil, 1)
	// The (+) fallback also needs a provider to match.
	check([]string{"cat/lib-1"}, 0)
}

func TestDoctorGroupsRuntimeProviderConflicts(t *testing.T) {
	db := t.TempDir()
	addDoctorRecord(t, db, "dev/runtime-5.44", "0/5.44", map[string]string{})
	addDoctorRecord(t, db, "dev/tool-bin-2", "2", map[string]string{})
	addDoctorRecord(t, db, "dev/bindings-1", "0", map[string]string{"IUSE_EFFECTIVE": "target_new", "USE": "target_new"})
	addDoctorRecord(t, db, "cat/one-1", "0", map[string]string{"RDEPEND": "dev/runtime:0/5.42= || ( =dev/runtime-5.42* =dev/runtime-5.40* dev/other )"})
	addDoctorRecord(t, db, "cat/two-1", "0", map[string]string{"RDEPEND": "dev/runtime:0/5.40= || ( ~dev/tool-1 ~dev/tool-bin-1 ) dev/bindings[target_old(-)]"})
	r, err := diagnoseDependencies(t.Context(), db, nil, nil)
	if err != nil || len(r.Findings) != 5 {
		t.Fatalf("report %+v: %v", r, err)
	}
	var raw bytes.Buffer
	if err := writeDependencyReport(&raw, r, true); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Conflicts []struct {
			Provider                   string
			Findings                   int
			Reasons                    map[string]int
			Consumers, Flags, Subslots []string
		} `json:"provider_conflicts"`
	}
	if err := json.Unmarshal(raw.Bytes(), &out); err != nil || len(out.Conflicts) != 3 {
		t.Fatalf("missing provider groups: %s %v", raw.String(), err)
	}
	a, b, c := out.Conflicts[0], out.Conflicts[1], out.Conflicts[2]
	if a.Provider != "dev/runtime" || a.Findings != 3 || a.Reasons["subslot"] != 2 || a.Reasons["version"] != 1 || len(a.Consumers) != 2 || strings.Join(a.Subslots, " ") != "0/5.40 0/5.42" {
		t.Fatal(a)
	}
	if b.Provider != "dev/bindings" || b.Reasons["undeclared"] != 1 || strings.Join(b.Flags, " ") != "target_old" {
		t.Fatal(b)
	}
	if c.Provider != "dev/tool-bin" || c.Reasons["version"] != 1 {
		t.Fatal(c)
	}
	raw.Reset()
	if err := writeDependencyReport(&raw, r, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3 findings affecting 2 packages", "0/5.40", "0/5.42", "Undeclared USE flags  target_old", "dev/tool-bin"} {
		if !strings.Contains(raw.String(), want) {
			t.Fatalf("missing %q in %s", want, raw.String())
		}
	}
	without, err := diagnoseDependencies(t.Context(), db, []string{"dev/runtime-5.44"}, nil)
	if err != nil || len(without.ProviderConflicts) != 2 || len(without.Findings) != 5 {
		t.Fatalf("wrong removal simulation: %+v, %v", without, err)
	}
	for _, g := range without.ProviderConflicts {
		if g.Provider == "dev/runtime" {
			t.Fatal("excluded provider still diagnosed")
		}
	}
}

func TestDependencySummaryKeepsNewFailuresAndFullEvidence(t *testing.T) {
	var r dependencyReport
	for i := range 10 {
		var f dependencyFinding
		f.Kind = "unsatisfied-dependency"
		f.Package = "cat/client-1"
		f.Requirement = "cat/lib:0/1="
		f.Providers = []string{"cat/lib-2:0/2"}
		f.Introduced = i == 9
		r.Findings = append(r.Findings, f)
	}
	saved := *verbose
	defer func() { *verbose = saved }()
	for _, detail := range []bool{false, true} {
		*verbose = detail
		var out bytes.Buffer
		if err := writeDependencyReport(&out, r, false); err != nil {
			t.Fatal(err)
		}
		want := 2
		if detail {
			want = 10
		}
		if strings.Count(out.String(), "cat/lib:0/1=") != want || !strings.Contains(out.String(), "NEW cat/client-1") || (!detail && !strings.Contains(out.String(), "8 additional findings")) {
			t.Fatal(out.String())
		}
	}
	var out bytes.Buffer
	if err := writeDependencyReport(&out, r, true); err != nil || strings.Count(out.String(), "cat/lib:0/1=") != 10 {
		t.Fatal(err, out.String())
	}
}
