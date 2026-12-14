package support

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRescueWithoutAriseState(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(t.TempDir(), "arise")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "../cmd/arise").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	run := func(args ...string) string {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"ROOT=" + root, "PATH=/nonexistent", "HOME=" + root}
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState.ExitCode() != 1 {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	for _, mode := range [][]string{{"--resume", "-p"}, {"--resume", "install", "-p"}} {
		if out := run(mode...); !strings.Contains(out, "could not resume") {
			t.Fatalf("resume did not reach checkpoint loader: %.160s", out)
		}
	}
	resume := filepath.Join(root, "resume")
	checkpoint := []byte(`{"packages":[{"cpv":"cat/leaf-1","atom":"cat/leaf-1:0","completed":false}],"world_selections":["cat/leaf"]}`)
	if err := os.WriteFile(resume, checkpoint, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "--resume-file", resume, "--resume", "--skipfirst", "--pretend", "--json")
	cmd.Env = []string{"ROOT=" + root, "PATH=/nonexistent"}
	data, err := cmd.CombinedOutput()
	var plan struct {
		Targets  []string
		Actions  []any
		Complete bool
	}
	if err != nil || json.Unmarshal(data, &plan) != nil || !plan.Complete || plan.Targets == nil || plan.Actions == nil || len(plan.Actions) != 0 {
		t.Fatalf("empty preview: %v %s", err, data)
	}
	if got, err := os.ReadFile(resume); err != nil || string(got) != string(checkpoint) {
		t.Fatalf("preview changed checkpoint: %s %v", got, err)
	}
	pkg := filepath.Join(root, "var/db/pkg/dev-lang/python-3.13.1")
	if err := os.MkdirAll(pkg, 0755); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"EAPI": "8", "SLOT": "3.13", "repository": "gentoo", "CONTENTS": "", "RDEPEND": "dev-libs/missing"} {
		if err := os.WriteFile(filepath.Join(pkg, field), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if out := run("rescue"); !strings.Contains(out, "diagnosis only") || !strings.Contains(out, "doctor deps") || !strings.Contains(out, "python3.13") || strings.Contains(out, "[y/N]") {
		t.Fatalf("guided diagnosis without a repository: %s", out)
	}
	if out := run("--pretend", "rescue"); !strings.Contains(out, "alternate root") {
		t.Fatalf("preview used a host index for a mounted root: %s", out)
	}
	if out := run("--approve-plan-sha256", strings.Repeat("a", 64), "rescue"); !strings.Contains(out, "use rescue apply") {
		t.Fatalf("guided rescue accepted digest approval: %s", out)
	}
	out := run("--json", "doctor", "rescue")
	if !json.Valid([]byte(out)) || !strings.Contains(out, "python3.13") || !strings.Contains(out, "doctor deps") {
		t.Fatalf("rescue: %s", out)
	}
	portage := filepath.Join(root, "var/db/pkg/sys-apps/portage-3.0")
	if err := os.MkdirAll(portage, 0755); err != nil {
		t.Fatal(err)
	}
	for field, value := range map[string]string{"EAPI": "8", "SLOT": "0", "repository": "gentoo", "CONTENTS": "sym /usr/bin/emerge -> ../lib/python-exec/python-exec2 123\nobj /usr/lib/python3.13/site-packages/portage/__init__.py 0123456789abcdef0123456789abcdef 123\n"} {
		if err := os.WriteFile(filepath.Join(portage, field), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	edb := filepath.Join(root, "var/cache/edb")
	if err := os.MkdirAll(edb, 0755); err != nil {
		t.Fatal(err)
	}
	queue := `{"resume":{"mergelist":[["ebuild","/","dev-lang/python-3.13.1","merge"]]}}`
	if err := os.WriteFile(filepath.Join(edb, "mtimedb"), []byte(queue), 0600); err != nil {
		t.Fatal(err)
	}
	if got := run("--json", "doctor", "portage"); !json.Valid([]byte(got)) || !strings.Contains(got, "dev-lang/python-3.13.1") {
		t.Fatal(got)
	}
	if out := run("rescue"); !strings.Contains(out, "doctor portage") || strings.Contains(out, "[y/N]") {
		t.Fatalf("guided rescue with pending Portage actions: %s", out)
	}
	out = run("--json", "doctor", "rescue")
	for _, want := range []string{"doctor portage", "installed --check sys-apps/portage", "/usr/bin/emerge", "portage/__init__.py"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	if err := os.Rename(filepath.Join(pkg, "CONTENTS"), filepath.Join(pkg, "saved")); err != nil {
		t.Fatal(err)
	}
	if out := run("rescue"); !strings.Contains(out, "doctor vdb") || strings.Contains(out, "[y/N]") {
		t.Fatalf("guided rescue with incomplete inventory: %s", out)
	}
	if out := run("doctor", "rescue"); !strings.Contains(out, "doctor vdb") || strings.Contains(out, "doctor deps") {
		t.Fatalf("incomplete inventory: %s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "var/lib/arise")); !os.IsNotExist(err) {
		t.Fatal("created Arise state")
	}
}
