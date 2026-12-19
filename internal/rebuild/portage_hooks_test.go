package rebuild

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/testgpg"
)

const portageState = `declare -x CATEGORY="app-misc"
declare -x PF="demo-1"
declare -x EAPI="8"
declare -x SLOT="0"
declare -x USE="foo"
declare -x MERGE_TYPE="buildonly"
declare -x ROOT="/buildhost"
declare -x D="/buildhost/image"
pkg_pretend ()
{
    leaked=yes
}
pkg_setup ()
{
    [[ -z $leaked && $MERGE_TYPE == binary ]] || die wrong-setup
    saved=setup
}
src_install ()
{
    die "ran a source phase"
}
pkg_preinst ()
{
    [[ $saved == setup && $USE == foo && $ROOT != /buildhost ]] || die wrong-pre
    printf prepared > "$D/witness"
}
pkg_postinst ()
{
    [[ $(cat "$ROOT/witness") == prepared ]] || die missing-payload
    elog "binary installed"
    saved=post
}
pkg_prerm ()
{
    [[ $saved == post && $REPLACED_BY_VERSION == 2 ]] || die wrong-prerm
}
pkg_postrm ()
{
    printf removed > "$ROOT/removed"
}
`

func portageFixture(t *testing.T, key testgpg.Key, state, phases string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo-1-1.gpkg.tar")
	meta, err := encodeBinaryMetadata(map[string]string{"CATEGORY": "app-misc", "PF": "demo-1", "EAPI": "8", "SLOT": "0", "USE": "foo", "IUSE": "foo", "repository": "gentoo", "DEFINED_PHASES": phases, "demo-1.ebuild": "EAPI=8\nSLOT=0\ndie 'sourced recipe'\n"}, []byte(state))
	if err != nil {
		t.Fatal(err)
	}
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: "demo-1-1", ImageRoot: t.TempDir(), Metadata: meta, SignManifest: key.Sign}); err != nil {
		t.Fatal(err)
	}
	return path
}

const portagePhases = "install postinst postrm preinst prerm pretend setup"

func TestPortageBinaryHooks(t *testing.T) {
	key := testgpg.New(t, "portage@example.invalid")
	cfg := signedLifecycleConfig(t, key)
	cfg.BinaryPackagePath = portageFixture(t, key, portageState, portagePhases)
	var calls []string
	var notices []string
	cfg.OnNotice = func(class, message string) { notices = append(notices, message) }
	cfg.OnPhaseStart = func(name string) { calls = append(calls, name) }
	const target = "=app-misc/demo-1"
	if err := PreflightBinaryPackage(target, cfg); err != nil {
		t.Fatal(err)
	}
	if len(calls) > 0 {
		t.Fatal("preflight executed hooks", calls)
	}
	if err := InstallBinaryPackage(t.Context(), target, cfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"pkg_pretend", "pkg_setup", "pkg_preinst", "pkg_postinst"}) {
		t.Fatal(calls)
	}
	if !slices.Contains(notices, "binary installed") {
		t.Fatal("missing post-install notice", notices)
	}
	dir := filepath.Join(cfg.VdbDir, "app-misc/demo-1")
	state, err := readRemovalFile(dir, "environment.bz2")
	if err != nil || !phaseproto.HasCompleteSavedEnvironment(state) || strings.TrimSpace(readInstalledValue(dir, "ARISE_PHASE_ENV_ABI")) != portage.PhaseEnvironmentABI {
		t.Fatalf("missing normalized VDB environment: %v", err)
	}
	cfg.AllowLiveUpgrade = true
	cfg.BinaryPackagePath = signedLifecyclePackage(t, key, "8", "2", "0", "pkg_setup () { :; }\n", "setup")
	if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-2", cfg); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(cfg.RootDir, "removed")); err != nil || string(data) != "removed" {
		t.Fatal(string(data), err)
	}
}

func TestPortageBinaryReplacesPortageInstall(t *testing.T) {
	key := testgpg.New(t, "portage@example.invalid")
	cfg := signedLifecycleConfig(t, key)
	cfg.AllowLiveUpgrade = true
	cfg.BinaryPackagePath = signedLifecyclePackage(t, key, "8", "2", "0", "pkg_setup () { :; }\n", "setup")
	dir := filepath.Join(cfg.VdbDir, "app-misc/demo-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	meta, err := encodeBinaryMetadata(map[string]string{"EAPI": "8", "USE": "foo", "SLOT": "0", "repository": "gentoo", "CONTENTS": "", "DEFINED_PHASES": portagePhases, "demo-1.ebuild": "EAPI=8\nSLOT=0\ndie 'stored recipe should not run'"}, []byte("declare -- saved=\"post\"\n"+portageState))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range meta {
		if err := os.WriteFile(filepath.Join(dir, k), v, 0644); err != nil {
			t.Fatal(err)
		}
	}
	const target = "=app-misc/demo-2"
	if err := PreflightBinaryPackage(target, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "USE"), []byte("bar\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinaryPackage(t.Context(), target, cfg); err == nil || !strings.Contains(err.Error(), "saved USE") {
		t.Fatalf("missed changed predecessor: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "USE"), meta["USE"], 0644); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinaryPackage(t.Context(), target, cfg); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(cfg.RootDir, "removed")); err != nil || string(data) != "removed" {
		t.Fatal(string(data), err)
	}
}

func TestPortageBinaryChecksImportedFunctionsBeforeDispatch(t *testing.T) {
	key := testgpg.New(t, "portage@example.invalid")
	cfg := signedLifecycleConfig(t, key)
	cfg.BinaryPackagePath = portageFixture(t, key, portageState+"unset -f pkg_postrm\n", portagePhases)
	cfg.OnPhaseStart = func(name string) { t.Errorf("ran %s", name) }
	const target = "=app-misc/demo-1"
	if err := PreflightBinaryPackage(target, cfg); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinaryPackage(t.Context(), target, cfg); err == nil || !strings.Contains(err.Error(), "pkg_postrm") {
		t.Fatalf("missing runtime hook: %v", err)
	}
	if _, err := os.Stat(cfg.VdbDir); !os.IsNotExist(err) {
		t.Fatal("modified VDB")
	}
}

func TestPortageBinaryHooksRejected(t *testing.T) {
	key := testgpg.New(t, "portage@example.invalid")
	for _, tc := range []struct{ name, state string }{
		{"unsigned-policy", portageState},
		{"wrong-key", portageState},
		{"missing", strings.Replace(portageState, "pkg_setup ()", "not_setup ()", 1)},
		{"duplicate", portageState + "pkg_setup ()\n{\n :\n}\n"},
		{"identity", strings.Replace(portageState, "demo-1", "demo-2", 1)},
		{"mismatched-use", strings.Replace(portageState, `USE="foo"`, `USE="bar"`, 1)},
		{"stripped-marker", phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + "\n" + portageState},
		{"legacy", "# ARISE_PHASE_STATE_V2\n" + portageState},
		{"corrupt", portageState + "\x00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := signedLifecycleConfig(t, key)
			if tc.name == "unsigned-policy" {
				cfg.BinaryPackageRequireSignature = false
			}
			signer := key
			if tc.name == "wrong-key" {
				signer = testgpg.New(t, "other@example.invalid")
			}
			cfg.BinaryPackagePath = portageFixture(t, signer, tc.state, portagePhases)
			cfg.OnPhaseStart = func(name string) { t.Errorf("ran %s", name) }
			if PreflightBinaryPackage("=app-misc/demo-1", cfg) == nil || InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg) == nil {
				t.Fatal("invalid package accepted")
			}
			if _, err := os.Stat(cfg.VdbDir); !os.IsNotExist(err) {
				t.Fatal("modified VDB")
			}
		})
	}
}
