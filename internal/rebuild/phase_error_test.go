package rebuild

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/diagnostic"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

func TestSourcePhaseFailureCarriesActionableDiagnostic(t *testing.T) {
	if _, err := exec.LookPath("sandbox"); err != nil {
		t.Skip("Portage sandbox is not installed")
	}
	base := t.TempDir()
	repo, root := filepath.Join(base, "repo"), filepath.Join(base, "root")
	packageDir := filepath.Join(repo, "app-misc", "failure-test")
	for _, path := range []string{packageDir, filepath.Join(repo, "eclass"), root} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	body := `EAPI=8
S="${WORKDIR}/${P}"
src_unpack() { mkdir -p "${S}"; }
src_configure() { printf 'configure: error: C compiler cannot create executables\n'; die 'configure failed'; }
`
	if err := os.WriteFile(filepath.Join(packageDir, "failure-test-1.ebuild"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := RebuildConfig{
		RepoDir: repo, RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"),
		DistfilesDir: filepath.Join(base, "distfiles"), WorkDirBase: filepath.Join(base, "work"),
		PhaseProtocol: true, Repository: "test", Repositories: []portage.RepoEntry{{Name: "test", Location: repo}},
		PhaseLogDir: filepath.Join(base, "logs"), JournalDir: filepath.Join(base, "journals"),
	}
	err := RebuildPackage(context.Background(), "app-misc/failure-test-1", &cfg)
	var failure *PhaseError
	if !errors.As(err, &failure) || failure.Phase != "src_configure" {
		t.Fatalf("source failure lost structured phase context: %v", err)
	}
	message, ok := diagnostic.Lookup(fmt.Errorf("outer operation: %w", err))
	if !ok || !strings.Contains(message.Summary, "C compiler could not link a test program") ||
		!strings.Contains(message.Summary, "app-misc/failure-test-1") || len(message.NextSteps) == 0 ||
		!strings.Contains(message.NextSteps[0], "config.log") {
		t.Fatalf("source failure diagnostic = %#v", message)
	}
	log, readErr := os.ReadFile(message.LogFile)
	if readErr != nil || !strings.Contains(string(log), "C compiler cannot create executables") {
		t.Fatalf("diagnostic did not preserve the actual build log: %q, %v", log, readErr)
	}
}

func TestPreflightSpaceAdviceUsesOnlyRecognizedBuildFilesystemFailures(t *testing.T) {
	const tmp = "/unavailable-arise-fixture/temp"
	for _, line := range []string{
		"There is NOT at least 1 GiB disk space at \"/usr\"",
		"There is NOT at least 512 MiB memory",
		"There is NOT at least 18446744073709551615 TiB disk space at \"" + tmp + "\"",
		"Checking for at least 1 GiB disk space at \"" + tmp + "\" ...",
	} {
		if got := preflightSpaceAdvice([]string{line}, tmp, "/work"); got != "" {
			t.Errorf("%s produced build-space advice: %s", line, got)
		}
	}
	got := preflightSpaceAdvice([]string{"There is NOT at least 2 GiB disk space at \"" + tmp + "\""}, tmp, "/work")
	if !strings.Contains(got, "2048 MiB") || !strings.Contains(got, "/work") || !strings.Contains(got, "--work-dir") || strings.Contains(got, "MiB available") {
		t.Errorf("unavailable filesystem: %s", got)
	}
}

func TestCompilerKillDiagnosticSurvivesNoisyParallelBuild(t *testing.T) {
	for _, cause := range []string{
		"x86_64-pc-linux-gnu-g++: fatal error: Killed signal terminated program cc1plus",
		"clang++: error: unable to execute command: Killed",
	} {
		events := []phaseproto.Event{{Kind: "elog", Class: "ERROR", Message: "Keep the failing source file"}}
		for i := 0; i < 30; i++ {
			events = append(events, phaseproto.Event{Kind: "log", Message: fmt.Sprintf("[%d/4039] g++ -I/build/failed-attempt -I%s -c source.cpp", i, strings.Repeat("x", 1500))})
		}
		events = append(events, phaseproto.Event{Kind: "log", Message: cause}, phaseproto.Event{Kind: "log", Message: "ninja: build stopped: subcommand failed."})
		failure := phaseExecutionError("llvm-core/llvm-23.1.6", "src_compile", events, "build.log", errors.New("exit 1"))
		msg := failure.UserDiagnostic()
		details := strings.Join(msg.Details, "\n")
		steps := strings.Join(msg.NextSteps, " ")
		if strings.Count(details, cause) != 1 {
			t.Fatalf("lost or repeated kill report for %s", cause)
		}
		if !strings.Contains(msg.Summary, "killed") || !strings.Contains(msg.Summary, "llvm-core/llvm") ||
			!strings.Contains(details, "Keep the failing source file") || len(details) > 1000 ||
			!strings.Contains(steps, "kernel log") || !strings.Contains(steps, "MAKEOPTS") || msg.LogFile != "build.log" {
			t.Fatalf("unexpected compiler diagnostic: %s, %.180s, %s", msg.Summary, details, steps)
		}
	}
}

func TestCompilerKillDiagnosticAvoidsUnrelatedFailures(t *testing.T) {
	for _, line := range []string{"Killed", "make: *** Error 137", "cc1plus: error: variable 'Killed' is unused", "clang: error: unable to execute command: no such file"} {
		err := &PhaseError{Phase: "src_compile", Package: "app-misc/test-1", Output: []string{line}}
		if msg := err.UserDiagnostic(); strings.Contains(msg.Summary, "killed") || strings.Contains(strings.Join(msg.NextSteps, " "), "MAKEOPTS") {
			t.Fatalf("unexpected memory advice for %q: %+v", line, msg)
		}
	}
}
