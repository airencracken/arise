package support

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseSizeReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test binary")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	const base = 28979360
	for _, tc := range []struct {
		size int64
		arch string
		warn bool
	}{
		{base, "linux/amd64", false}, {base + base/20, "linux/amd64", false}, {base + base/20 + 1, "linux/amd64", true}, {base * 2, "linux/arm64", false},
	} {
		if err := os.Truncate(path, tc.size); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", "../scripts/report-binary-size.sh", path, tc.arch).CombinedOutput()
		if err != nil || !strings.Contains(string(out), fmt.Sprint(tc.size)) || strings.Contains(string(out), "Warning") != tc.warn || strings.Contains(string(out), "from 0.1.15") != (tc.arch == "linux/amd64") {
			t.Fatalf("%+v: %s %v", tc, out, err)
		}
	}
	if err := exec.Command("bash", "../scripts/report-binary-size.sh", path+".missing", "linux/amd64").Run(); err == nil {
		t.Fatal("missing binary passed")
	}
}
