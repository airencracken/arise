package rescueverify

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSelectorsAndDryRun(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	for target, want := range map[string]string{
		"clang:19":          "/usr/lib/llvm/19/bin/clang-19",
		"perl":              "/usr/bin/perl",
		"rust-bin:1.98.1":   "/opt/rust-bin-1.98.1/bin/rustc",
		"python-cffi:3.14t": "/usr/bin/python3.14t",
	} {
		got, err := Run(t.Context(), target, true)
		if err != nil || got.Program != want || got.Stage != "preview" || !got.Preview || got.Verified || got.Problem != "" {
			t.Fatalf("%s: %+v %v", target, got, err)
		}
	}
	for _, bad := range []string{"", "clang:0", "clang:019", "clang:../19", "clang:19\n", "perl -e", "python-cffi:3.14/../sh", "rust-bin:1.85.0;true", "/bin/sh"} {
		if _, err := Run(t.Context(), bad, false); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestProbeFailuresAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("CFLAGS", "poison")
	for _, tc := range []struct{ script, stage, problem string }{
		{"exit 0", "run", "no such file"},
		{"echo bad >&2; exit 3", "compile-link", "bad"},
		{"cp /bin/true probe", "run", "expected result"},
		{"cp /bin/false probe", "run", "exit status 1"},
		{`test -z "$CFLAGS" && test "$HOME" = "$TMPDIR" && test "$PWD" = "$HOME" || exit 7
cat >probe <<'END'
#!/bin/sh
echo arise-probe-ok
END
chmod +x probe`, "complete", ""},
	} {
		p := probe{program: "/bin/sh", args: []string{"-c", tc.script}, source: "x"}
		got := p.run(t.Context(), "fixture", false)
		if got.Stage != tc.stage || got.Verified != (tc.problem == "") || !strings.Contains(got.Problem, tc.problem) {
			t.Errorf("%q: %+v", tc.script, got)
		}
		if files, err := os.ReadDir(tmp); err != nil || len(files) > 0 {
			t.Fatalf("left %v: %v", files, err)
		}
	}
}

func TestProbeTimeoutAndBoundedOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	r := probe{program: "/bin/sh", args: []string{"-c", "sleep 60 & wait"}}.run(ctx, "fixture", false)
	if r.Verified || !strings.Contains(r.Problem, "deadline exceeded") {
		t.Fatal(r)
	}
	r = probe{program: "/bin/sh", args: []string{"-c", "head -c 65536 /dev/zero >&2; exit 2"}}.run(t.Context(), "fixture", false)
	if r.Verified || len(r.Problem) < 4096 || len(r.Problem) > 4200 {
		t.Fatalf("unexpected problem length: %d", len(r.Problem))
	}
}

func TestProbeUsesAbsoluteTempPath(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TMPDIR", ".")
	p := probe{program: "/bin/sh", args: []string{"-c", `test "$PWD" = "$HOME" && echo arise-probe-ok`}}
	if r := p.run(t.Context(), "fixture", false); !r.Verified {
		t.Fatal(r)
	}
}

func TestProbeRejectsTruncatedResult(t *testing.T) {
	p := probe{program: "/bin/sh", args: []string{"-c", `printf 'arise-probe-ok%5000sbad' ''`}}
	if r := p.run(t.Context(), "fixture", false); r.Verified || r.Stage != "run" {
		t.Fatal(r)
	}
}
