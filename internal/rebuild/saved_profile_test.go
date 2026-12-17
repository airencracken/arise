package rebuild

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/testgpg"
	"github.com/airencracken/gentooling/pmscheck"
)

// PMS 9.1 and 11.1–2. The current profile is intentionally different from
// the builder's. Verify both the saved list and its child process visibility.
func TestPMSSavedProfile(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "saved-profile@example.invalid")
	for _, tc := range pmscheck.SavedProfileCases() {
		for _, mode := range []string{"source", "binary"} {
			t.Run(tc.EAPI+"/"+mode, func(t *testing.T) {
				t.Parallel()
				builder, eb := prefixFixture(t)
				setLifecycleProfile(t, &builder, tc.EAPI, tc.BuildDefaults)
				if err := os.WriteFile(eb, []byte(tc.Recipe), 0644); err != nil {
					t.Fatal(err)
				}
				const cpv = "app-misc/probe-1"
				cfg := &builder
				if mode == "binary" {
					builder.BuildOnly, builder.BuildPackage, builder.PackageDir = true, true, t.TempDir()
					cfg = signedLifecycleConfig(t, key)
					cfg.EPrefix = builder.EPrefix
					cfg.BrootDir = t.TempDir()
					cfg.VdbDir = filepath.Join(cfg.RootDir, cfg.EPrefix, "var/db/pkg")
				}
				if err := PreflightPackageContext(t.Context(), cpv, &builder); err != nil {
					t.Fatal(err)
				}
				if err := RebuildPackage(t.Context(), cpv, &builder); err != nil {
					t.Fatal(err)
				}
				setLifecycleProfile(t, cfg, tc.EAPI, tc.CurrentDefaults)
				if mode == "binary" {
					cfg.BinaryPackagePath = signBuiltPackage(t, key, &builder, "probe-1")
					if err := InstallBinaryPackage(t.Context(), cpv, cfg); err != nil {
						t.Fatal(err)
					}
				}
				check := func(path, want string) {
					t.Helper()
					got, err := os.ReadFile(filepath.Join(cfg.RootDir, cfg.EPrefix, path))
					if err != nil || string(got) != want {
						t.Fatalf("%s: %q (%v), want %q", path, got, err, want)
					}
				}
				check("usr/share/probe/profile", tc.Initial)
				db := filepath.Join(cfg.VdbDir, cpv)
				life, err := OpenInstalledLifecycle(db, cfg)
				if err != nil {
					t.Fatal(err)
				}
				defer life.Close()
				if err := merge.UnmergeWithConfig(t.Context(), merge.UnmergeConfig{
					RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: db, JournalDir: cfg.JournalDir,
					BeforeRemoval: func() error { return life.Run(t.Context(), "pkg_prerm") },
					AfterRemoval:  func() error { return life.Run(t.Context(), "pkg_postrm") },
				}); err != nil {
					t.Fatal(err)
				}
				check("profile-trace", tc.Trace)
			})
		}
	}
}
