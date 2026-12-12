package perf

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestParseSmapsRollupComputesRSSPSSAndUSS(t *testing.T) {
	data := []byte("Rss: 100 kB\nPss: 60 kB\nPrivate_Clean: 10 kB\nPrivate_Dirty: 20 kB\nPrivate_Hugetlb: 2 kB\nShared_Clean: 70 kB\n")
	got := parseSmapsRollup(data)
	if got.RSSBytes != 100*1024 || got.PSSBytes != 60*1024 || got.USSBytes != 32*1024 {
		t.Fatalf("memory = %+v", got)
	}
}

func TestParseProcessIOReportsStorageBytesAndRejectsMalformedValues(t *testing.T) {
	data := []byte("rchar: 999\nread_bytes: 4096\nwrite_bytes: 8192\ncancelled_write_bytes: 2048\nread_bytes: hostile\n")
	readBytes, writeBytes := parseProcessIO(data)
	if readBytes != 4096 || writeBytes != 8192 {
		t.Fatalf("process I/O = read %d write %d", readBytes, writeBytes)
	}
}

func TestColdCacheBenchmarkRequiresRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("test requires a non-root runner")
	}
	_, err := executePrepared(context.Background(), Command{Path: "true"}, true)
	if err == nil {
		t.Fatal("non-root cold-cache benchmark was accepted")
	}
}

func TestRunRequiresEquivalentOutput(t *testing.T) {
	w := Workload{Name: "test", Runs: 2, Cases: []Case{{
		Name: "same", Normalize: "sorted-lines", MinSpeedup: speedupPtr(0),
		Arise:     Command{Tool: "arise", Path: "printf", Args: []string{"b\\na\\n"}},
		Reference: Command{Tool: "reference", Path: "printf", Args: []string{"a\\nb\\n"}},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllEquivalent || !r.Results[0].Equivalent {
		t.Fatal("sorted equivalent output rejected")
	}
	if r.Results[0].AriseMedianNS <= 0 || len(r.Results[0].Arise) != 2 {
		t.Fatal("timing samples missing")
	}
	if r.Results[0].Arise[0].MemorySampleCount == 0 {
		t.Fatal("process-tree memory samples missing")
	}
	if r.Results[0].Arise[0].PeakProcessCount == 0 {
		t.Fatal("process-tree process count missing")
	}
}

func TestRunDetectsMismatch(t *testing.T) {
	w := Workload{Name: "test", Runs: 1, Cases: []Case{{
		Name: "different", Normalize: "exact", MinSpeedup: speedupPtr(0),
		Arise:     Command{Path: "printf", Args: []string{"a"}},
		Reference: Command{Path: "printf", Args: []string{"b"}},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if r.AllEquivalent || r.Results[0].Equivalent {
		t.Fatal("mismatch accepted")
	}
}

func TestRunUsesPostBuildValidation(t *testing.T) {
	aValidate := Command{Path: "printf", Args: []string{"app-editors/vim\n"}}
	rValidate := Command{Path: "printf", Args: []string{"app-editors/vim\n"}}
	w := Workload{Name: "index", Runs: 1, Cases: []Case{{
		Name: "build", Normalize: "sorted-lines",
		Arise: Command{Path: "printf", Args: []string{"arise build log"}}, Reference: Command{Path: "printf", Args: []string{"eix build log"}},
		AriseValidate: &aValidate, ReferenceValidate: &rValidate,
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllEquivalent {
		t.Fatal("equivalent post-build indexes rejected because build logs differ")
	}
	result := r.Results[0]
	if result.MinSpeedup != 1 || !result.PerformanceEnforced || r.AllPassed != (result.Speedup >= 1) {
		t.Fatalf("default speedup target evaluated incorrectly: %+v", result)
	}
}

func TestPackageNamesNormalization(t *testing.T) {
	w := Workload{Name: "test", Runs: 1, Cases: []Case{{
		Name: "package names", Normalize: "package-names", MinSpeedup: speedupPtr(0),
		Arise:     Command{Path: "printf", Args: []string{"firefox\\nfirefox-bin\\n"}},
		Reference: Command{Path: "printf", Args: []string{"www-client/firefox-bin\\nwww-client/firefox\\n"}},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllEquivalent {
		t.Fatal("package-name normalization rejected equivalent results")
	}
}

func TestEmergeSearchNormalization(t *testing.T) {
	w := Workload{Name: "test", Runs: 1, Cases: []Case{{
		Name: "emerge search", Normalize: "search-package-names", MinSpeedup: speedupPtr(0),
		Arise: Command{Path: "printf", Args: []string{"firefox\\nfirefox-bin\\n"}},
		Reference: Command{Path: "printf", Args: []string{
			"[ Results for search key : firefox ]\\nSearching...\\n*  www-client/firefox\\n*  www-client/firefox-bin [ Masked ]\\n[ Applications found : 2 ]\\n",
		}},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllEquivalent {
		t.Fatal("emerge search normalization rejected equivalent results")
	}
}

func TestPackagePlanNormalization(t *testing.T) {
	arise := `{"schema":1,"actions":[{"action":"install","cpv":"net-im/signal-desktop-bin-1","slot":"0","repository":"gentoo","merge_type":"source"}]}`
	emerge := `[ebuild  N     ] net-im/signal-desktop-bin-1:0::gentoo`
	if got, want := string(normalize([]byte(arise), "package-plan")), string(normalize([]byte(emerge), "package-plan")); got != want {
		t.Fatalf("plan normalization differs:\nArise: %s\nemerge: %s", got, want)
	}
}

func TestRunUsesSemanticPackagePlanEquivalence(t *testing.T) {
	arise := `{"schema":1,"actions":[{"action":"install","cpv":"net-im/signal-desktop-bin-1","slot":"0","repository":"gentoo","merge_type":"source","use_enabled":["extra","ssl"]}]}`
	emerge := `[ebuild  N     ] net-im/signal-desktop-bin-1:0::gentoo USE="ssl"`
	w := Workload{Name: "resolver", Runs: 1, Cases: []Case{{
		Name: "plan", Normalize: "package-plan", MinSpeedup: speedupPtr(0),
		Arise: Command{Path: "printf", Args: []string{arise}}, Reference: Command{Path: "printf", Args: []string{emerge}},
	}}}
	report, err := Run(context.Background(), w, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !report.AllEquivalent {
		t.Fatal("semantic plan equivalence rejected Arise-only non-Portage output flags")
	}
}

func TestRunRejectsEquivalentBelowSpeedupTarget(t *testing.T) {
	w := Workload{Name: "test", Runs: 2, Cases: []Case{{
		Name: "slow", Normalize: "exit-code", MinSpeedup: speedupPtr(math.MaxFloat64),
		Arise: Command{Path: "true"}, Reference: Command{Path: "true"},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllEquivalent {
		t.Fatal("commands should be behaviorally equivalent")
	}
	if r.AllPassed || r.Results[0].PerformancePass {
		t.Fatal("equivalent result below the required speedup passed")
	}
}

func TestRunReportsButDoesNotEnforceAspirationalTarget(t *testing.T) {
	w := Workload{Name: "test", Runs: 1, Cases: []Case{{
		Name: "native target", Normalize: "exit-code", ReportOnly: true, MinSpeedup: speedupPtr(math.MaxFloat64),
		Arise: Command{Path: "true"}, Reference: Command{Path: "true"},
	}}}
	r, err := Run(context.Background(), w, "fixture-1")
	if err != nil {
		t.Fatal(err)
	}
	if !r.AllPassed || r.Results[0].PerformancePass || r.Results[0].PerformanceEnforced {
		t.Fatal("aspirational performance target affected workload status")
	}
}

func speedupPtr(value float64) *float64 { return &value }

func TestLoadWorkloadValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workload.json")
	if err := os.WriteFile(path, []byte(`{"name":"x","runs":1,"cases":[{"name":"x","normalize":"bad","arise":{"path":"a"},"reference":{"path":"b"}}]}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadWorkload(path); err == nil {
		t.Fatal("invalid normalizer accepted")
	}
}

func TestRejectedComparisonsCannotClaimSpeedups(t *testing.T) {
	plan := Command{Path: "printf", Args: []string{`{"schema":1,"complete":false,"actions":[]}`}}
	empty := Command{Path: "printf", Args: []string{"Total: 0 packages"}}
	failure := Command{Path: "false"}
	unverified := Command{Path: "printf", Args: []string{`{"schema":1,"complete":true,"resolution":{"verified":false},"actions":[]}`}}
	for _, c := range []Case{
		{Name: "unverified", Normalize: "package-plan", Arise: unverified, Reference: empty},
		{Name: "incomplete", Normalize: "package-plan", Arise: plan, Reference: empty},
		{Name: "failed pair", Normalize: "search-package-names", Arise: failure, Reference: failure},
		{Name: "failed timed command", Normalize: "exact", Arise: failure, Reference: empty, AriseValidate: &empty, ReferenceValidate: &empty},
		{Name: "mismatch", Normalize: "exact", Arise: empty, Reference: plan},
	} {
		r, err := runCase(t.Context(), c, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		if r.Equivalent || r.Speedup != 0 || r.PerformancePass {
			t.Errorf("%s: equivalent=%t speedup=%v pass=%t", c.Name, r.Equivalent, r.Speedup, r.PerformancePass)
		}
	}
}

func TestExplicitSearchMissRequiresSilentStatusOne(t *testing.T) {
	miss := Command{Path: "sh", Args: []string{"-c", "exit 1"}}
	for _, tc := range []struct {
		script string
		want   bool
	}{
		{"exit 1", true},
		{"exit 0", false},
		{"exit 2", false},
		{"echo cat/pkg; exit 1", false},
		{"echo error >&2; exit 1", false},
	} {
		c := Case{Normalize: "search-miss", Arise: miss, Reference: Command{Path: "sh", Args: []string{"-c", tc.script}}}
		r, err := runCase(t.Context(), c, 1, 2)
		if err != nil || r.Equivalent != tc.want || r.WarmupFailed == tc.want || !tc.want && r.Speedup != 0 {
			t.Errorf("reference %q: equivalent=%v warmupFailed=%v err=%v", tc.script, r.Equivalent, r.WarmupFailed, err)
		}
	}
}
