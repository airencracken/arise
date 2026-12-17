// Package rescueverify runs explicit smoke tests on a trusted local system.
// Installed database checks never invoke these programs.
package rescueverify

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const marker = "arise-probe-ok"

type Report struct {
	Schema   int    `json:"schema"`
	Target   string `json:"target"`
	Program  string `json:"program"`
	Scope    string `json:"scope"`
	Preview  bool   `json:"preview"`
	Verified bool   `json:"verified"`
	Stage    string `json:"stage"`
	Problem  string `json:"problem,omitempty"`
}

type probe struct {
	program, scope, source string
	args                   []string
}

var (
	clang  = regexp.MustCompile(`^clang:[1-9][0-9]{0,2}$`)
	python = regexp.MustCompile(`^python-cffi:3\.(0|[1-9][0-9]?)t?$`)
	rust   = regexp.MustCompile(`^rust-bin:[1-9][0-9]{0,2}\.[0-9]{1,3}\.[0-9]{1,3}$`)
)

// Require a single canonical selector. Never accept a command or executable
// path from a saved plan, an installed record or the caller's search path.
func lookup(target string) (probe, error) {
	_, version, _ := strings.Cut(target, ":")
	switch {
	case clang.MatchString(target):
		return probe{
			program: "/usr/lib/llvm/" + version + "/bin/clang-" + version,
			scope:   "Compile, link and run native C with Clang " + version,
			source:  "#include <stdio.h>\n#if __clang_major__ != " + version + "\n#error unexpected Clang version\n#endif\nint main(void) { return puts(\"" + marker + "\") < 0; }\n",
			args:    []string{"-x", "c", "-", "-o", "probe"},
		}, nil
	case rust.MatchString(target):
		return probe{
			program: "/opt/rust-bin-" + version + "/bin/rustc",
			scope:   "Compile, link and run native Rust",
			source:  "fn main() { println!(\"" + marker + "\"); }\n",
			args:    []string{"--crate-name", "arise_probe", "-", "-o", "probe"},
		}, nil
	case target == "perl":
		return probe{
			program: "/usr/bin/perl", scope: "Parse an integer with Perl Getopt::Long",
			args: []string{"-T", "-MGetopt::Long", "-e", `my $n; @ARGV=("--value","42"); die unless GetOptions("value=i" => \$n) && $n==42; print "arise-probe-ok\n";`},
		}, nil
	case python.MatchString(target):
		return probe{
			program: "/usr/bin/python" + version, scope: "Import Python CFFI and allocate an integer with its native backend",
			args: []string{"-I", "-B", "-c", `import cffi, _cffi_backend
x=cffi.FFI().new("int *",42)
if x[0]!=42: raise RuntimeError("unexpected integer")
print("arise-probe-ok")`},
		}, nil
	default:
		return probe{}, fmt.Errorf("expected clang:MAJOR, perl, python-cffi:3.X or rust-bin:X.Y.Z")
	}
}

func Run(ctx context.Context, target string, preview bool) (Report, error) {
	p, err := lookup(target)
	if err != nil {
		return Report{}, err
	}
	return p.run(ctx, target, preview), nil
}

func (p probe) run(ctx context.Context, target string, preview bool) Report {
	report := Report{Schema: 1, Target: target, Program: p.program, Scope: p.scope, Preview: preview, Stage: "preview"}
	if preview {
		return report
	}
	report.Stage = "prepare"
	base, err := filepath.Abs(os.TempDir())
	if err != nil {
		report.Problem = err.Error()
		return report
	}
	dir, err := os.MkdirTemp(base, "arise-verify-")
	if err != nil {
		report.Problem = err.Error()
		return report
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	program, args := p.program, p.args
	if p.source != "" {
		report.Stage = "compile-link"
		if err := runStep(ctx, dir, program, args, p.source); err != nil {
			report.Problem = err.Error()
			return report
		}
		program, args = filepath.Join(dir, "probe"), nil
	}
	report.Stage = "run"
	if err := runStep(ctx, dir, program, args, ""); err != nil {
		report.Problem = err.Error()
		return report
	}
	report.Stage = "complete"
	report.Verified = true
	return report
}

type limitedOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (o *limitedOutput) Write(data []byte) (int, error) {
	n := min(4096-o.buf.Len(), len(data))
	o.buf.Write(data[:n])
	o.truncated = o.truncated || n != len(data)
	return len(data), nil
}

func runStep(ctx context.Context, dir, program string, args []string, source string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stdin = strings.NewReader(source)
	var stdout, stderr limitedOutput
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if msg := strings.TrimSpace(stderr.buf.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	if source == "" && (stdout.truncated || strings.TrimSpace(stdout.buf.String()) != marker) {
		return fmt.Errorf("program exited successfully without the expected result")
	}
	return nil
}

func Supported(target string) bool {
	_, err := lookup(target)
	return err == nil
}
