package rebuild

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/portage"
)

// Simulate a competing writer at the actual worker boundaries. A standalone
// uninstall or config must not be able to enter while any of these run.
func TestPMSPhaseExclusivity(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			body := "EAPI=" + eapi + `
SLOT=0
S=$WORKDIR
pkg_pretend() { :; }
pkg_setup() { :; }
src_compile() { :; }
src_install() { echo hello > probe && insinto /usr/share && doins probe || die; }
pkg_preinst() { :; }
pkg_postinst() { :; }
`
			if err := os.WriteFile(eb, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			observed := map[string]int{}
			cfg.OnPhaseStart = func(phase string) {
				observed[phase]++
				checkCompetingWriter(t, cfg.VdbDir, phase)
			}
			if err := PreflightPackage("app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			for _, phase := range []string{"pkg_pretend", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_install", "pkg_preinst", "pkg_postinst"} {
				if observed[phase] != 1 {
					t.Errorf("%s ran %d times", phase, observed[phase])
				}
			}
			checkPhaseRelease(t, cfg.VdbDir)
		})
	}
}

func checkPhaseRelease(t *testing.T, vdb string) {
	t.Helper()
	lock, err := oplock.TryAcquireVDB(vdb)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestPMSQueuedSourceCancellation(t *testing.T) {
	cfg, eb := prefixFixture(t)
	if err := os.WriteFile(eb, []byte("EAPI=9\nSLOT=0\nS=$WORKDIR\nsrc_install() { :; }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	holder, err := oplock.TryAcquireVDB(cfg.VdbDir)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Release()
	cfg.BeforeSourceBuild = func(context.Context) error { t.Error("removed blocker while queued"); return nil }
	cfg.OnPhaseStart = func(phase string) { t.Errorf("%s ran while queued", phase) }
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if err := RebuildPackage(ctx, "app-misc/probe-1", &cfg); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancellation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/probe-1")); !os.IsNotExist(err) {
		t.Fatalf("unexpected install: %v", err)
	}
}

func checkCompetingWriter(t *testing.T, vdb, phase string) {
	t.Helper()
	lock, err := oplock.TryAcquireVDB(vdb)
	if err == nil {
		if err := lock.Release(); err != nil {
			t.Error(err)
		}
	}
	if !errors.Is(err, oplock.ErrBusy) {
		t.Errorf("%s allowed competing operation: %v", phase, err)
	}
}

func TestPMSSetupDrift(t *testing.T) {
	cfg, eb := prefixFixture(t)
	cfg.BuildOnly, cfg.BuildPackage = true, true
	cfg.PackageDir = t.TempDir()
	body := "EAPI=9\nSLOT=0\nS=$WORKDIR\nsrc_install() { :; }\n"
	if err := os.WriteFile(eb, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if err := PreflightPackage("app-misc/probe-1", &cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eb, []byte(body+"pkg_setup() { die 'unexpected setup ran'; }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg)
	if err == nil || !strings.Contains(err.Error(), "pkg_setup changed since preflight") {
		t.Fatalf("changed setup: %v", err)
	}
	if entries, err := os.ReadDir(cfg.PackageDir); err != nil || len(entries) != 0 {
		t.Fatalf("published stale package: %v %v", entries, err)
	}
	checkPhaseRelease(t, cfg.VdbDir)
}

func TestPMSPrivateStageCancellation(t *testing.T) {
	cfg, eb := prefixFixture(t)
	cfg.EPrefix = ""
	cfg.VdbDir = filepath.Join(cfg.RootDir, "var/db/pkg")
	cfg.StageForInstall = true
	if err := os.MkdirAll(cfg.VdbDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eb, []byte(`EAPI=9
SLOT=0
S=$WORKDIR
src_install() { echo hello > probe && insinto /usr/share && doins probe || die; }
`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := PreflightPackage("app-misc/probe-1", &cfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var packaged, extracted bool
	cfg.OnStage = func(stage string) {
		switch stage {
		case "package":
			packaged = true
		case "extract":
			extracted = true
			cancel()
		case "merge":
			t.Error("merge after cancellation")
		}
	}
	cfg.OnTransactionCommit = func(error) error { t.Error("unexpected commit"); return nil }
	if err := RebuildPackage(ctx, "app-misc/probe-1", &cfg); !errors.Is(err, context.Canceled) || !packaged || !extracted {
		t.Fatalf("package=%t extract=%t err=%v", packaged, extracted, err)
	}
	for _, path := range []string{filepath.Join(cfg.VdbDir, "app-misc/probe-1"), filepath.Join(cfg.RootDir, "usr/share/probe")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected install at %q: %v", path, err)
		}
	}
	if entries, err := os.ReadDir(cfg.WorkDirBase); err != nil || len(entries) != 0 {
		t.Errorf("leaked work: %v %v", entries, err)
	}
	checkPhaseRelease(t, cfg.VdbDir)
}

// Check all three installed package queries in a real, split-root Prefix
// build. The build host and SDK must stay stable while the target is built.
func TestPMSCrossRootExclusion(t *testing.T) {
	t.Parallel()
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			cfg.SysrootDir = t.TempDir()
			cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"FEATURES": "test"}}
			sdk := cfg.SysrootDir
			if eapi == "7" {
				sdk = filepath.Join(sdk, cfg.EPrefix)
			}
			sdkVDB := filepath.Join(sdk, "var/db/pkg")
			hostVDB := filepath.Join(cfg.BrootDir, "var/db/pkg")
			if err := os.MkdirAll(sdkVDB, 0755); err != nil {
				t.Fatal(err)
			}
			body := "EAPI=" + eapi + `
SLOT=0
S=$WORKDIR
pkg_pretend() { :; }
pkg_setup() { :; }
src_test() { :; }
src_install() { echo ready > probe && insinto /usr/share && doins probe || die; }
pkg_postinst() { :; }
`
			if err := os.WriteFile(eb, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
			seen := map[string]int{}
			cfg.OnPhaseStart = func(phase string) {
				seen[phase]++
				checkCompetingWriter(t, hostVDB, phase+" BROOT")
				checkCompetingWriter(t, sdkVDB, phase+" ESYSROOT")
				checkCompetingWriter(t, cfg.VdbDir, phase+" EROOT")
			}
			if err := PreflightPackageContext(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); err != nil {
				t.Fatal(err)
			}
			for _, phase := range []string{"pkg_pretend", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_test", "src_install", "pkg_preinst", "pkg_postinst"} {
				if seen[phase] != 1 {
					t.Errorf("%s: ran %d times", phase, seen[phase])
				}
			}
			for _, path := range []string{hostVDB, sdkVDB} {
				if _, err := os.Stat(oplock.PortageLockPath(path)); !os.IsNotExist(err) {
					t.Errorf("unexpected mutation lock %q: %v", path, err)
				}
				checkPhaseRelease(t, path)
			}
			checkPhaseRelease(t, cfg.VdbDir)
		})
	}
}

func TestPMSBuildRootRecheck(t *testing.T) {
	cfg, eb := prefixFixture(t)
	if err := os.WriteFile(eb, []byte("EAPI=9\nSLOT=0\nS=$WORKDIR\n"), 0644); err != nil {
		t.Fatal(err)
	}
	host := filepath.Join(cfg.BrootDir, "var/db/pkg")
	drift := errors.New("host changed")
	cfg.ValidateBuildRoots = func() error {
		checkCompetingWriter(t, host, "recheck")
		return drift
	}
	cfg.OnPhaseStart = func(phase string) { t.Errorf("phase ran after drift: %s", phase) }
	if err := RebuildPackage(t.Context(), "app-misc/probe-1", &cfg); !errors.Is(err, drift) {
		t.Fatalf("drift result: %v", err)
	}
	checkPhaseRelease(t, host)
	checkPhaseRelease(t, cfg.VdbDir)
}
