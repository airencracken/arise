package rebuild

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/testgpg"
)

func signedLifecycleConfig(t *testing.T, key testgpg.Key) *RebuildConfig {
	t.Helper()
	root := t.TempDir()
	keyring := filepath.Join(t.TempDir(), "trusted.gpg")
	if err := os.WriteFile(keyring, key.Public, 0600); err != nil {
		t.Fatal(err)
	}
	return &RebuildConfig{RootDir: root, RepoDir: t.TempDir(), VdbDir: filepath.Join(root, "var/db/pkg"),
		ConfigRoot: root, WorkDirBase: t.TempDir(), JournalDir: t.TempDir(), PhaseLogDir: t.TempDir(),
		PhaseProtocol: true, BinaryPackageRequireSignature: true, BinaryPackageTrustedKeyring: keyring}
}

func signedLifecyclePackage(t *testing.T, key testgpg.Key, api, version, slot, state string, phases ...string) string {
	t.Helper()
	return signedLifecyclePackageAt(t, key, "", api, version, slot, state, phases...)
}

func signedLifecyclePackageAt(t *testing.T, key testgpg.Key, prefix, api, version, slot, state string, phases ...string) string {
	t.Helper()
	pf := "demo-" + version
	path := filepath.Join(t.TempDir(), pf+".gpkg.tar")
	var hooks []string
	for _, phase := range phases {
		hooks = append(hooks, "pkg_"+phase)
	}
	environment := phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + " " + strings.Join(hooks, " ") + "\nEAPI=" + api + "\nMERGE_TYPE=buildonly\n" + state
	meta, err := encodeBinaryMetadata(map[string]string{
		"CATEGORY": "app-misc", "PF": pf, "SLOT": slot, "EAPI": api, "repository": "test",
		"ARISE_PHASE_ENV_ABI": portage.PhaseEnvironmentABI, "DEFINED_PHASES": strings.Join(phases, " "),
		pf + ".ebuild": "EAPI=" + api + "\nSLOT=" + slot + "\ndie 'sourced stored recipe'\n",
	}, []byte(environment))
	if err != nil {
		t.Fatal(err)
	}
	if prefix != "" {
		meta["EPREFIX"] = []byte(prefix + "\n")
	}
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: pf, ImageRoot: t.TempDir(), Metadata: meta, SignManifest: key.Sign}); err != nil {
		t.Fatal(err)
	}
	return path
}

// PMS 9.1.2, 9.2, 11.1.2 and 11.3. Trace actual hooks as well as
// dispatches. A binary install must not re-run the recorded src phases.
const binaryOrderState = `
src_install () { die "source phase on binary"; }
pkg_pretend () {
	[[ $MERGE_TYPE == binary ]] || die "wrong merge type"
	pretend_leak=1
}
pkg_setup () {
	[[ ! ${pretend_leak+x} && $MERGE_TYPE == binary ]] || die "pretend leaked"
	stage=setup
}
pkg_preinst () {
	[[ $stage == setup ]] || die "lost setup"
	echo "pre $PVR:$SLOT [${REPLACING_VERSIONS-unset}]" >> "$EROOT/order"
	stage=pre
}
pkg_postinst () {
	[[ $stage == pre ]] || die "lost pre"
	echo "post $PVR:$SLOT [${REPLACING_VERSIONS-unset}]" >> "$EROOT/order"
	stage=post
}
pkg_prerm () {
	[[ $MERGE_TYPE == binary ]] || die "wrong pkg_prerm merge type: $MERGE_TYPE"
	[[ $stage == post ]] || die "lost post"
	echo "prerm $PVR:$SLOT [${REPLACED_BY_VERSION-unset}]" >> "$EROOT/order"
	stage=prerm
}
pkg_postrm () {
	[[ $MERGE_TYPE == binary ]] || die "wrong pkg_postrm merge type: $MERGE_TYPE"
	[[ $stage == prerm ]] || die "lost prerm"
	echo "postrm $PVR:$SLOT [${REPLACED_BY_VERSION-unset}]" >> "$EROOT/order"
}
`

func TestPMSBinaryReplacementOrder(t *testing.T) {
	testBinaryReplacementOrder(t, "")
}

func TestPMSPrefixBinaryReplacementOrder(t *testing.T) {
	testBinaryReplacementOrder(t, "/opt/test prefix")
}

func testBinaryReplacementOrder(t *testing.T, prefix string) {
	t.Parallel()
	key := testgpg.New(t, "order@example.invalid")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg := signedLifecycleConfig(t, key)
			cfg.EPrefix = prefix
			cfg.BrootDir = t.TempDir()
			cfg.VdbDir = filepath.Join(cfg.RootDir, prefix, "var/db/pkg")
			if err := os.MkdirAll(cfg.VdbDir, 0755); err != nil {
				t.Fatal(err)
			}
			var trace []string
			cfg.OnPhaseStart = func(phase string) { trace = append(trace, phase) }
			var order strings.Builder
			old := ""
			for _, version := range []string{"1-r1", "2-r2", "2-r2", "1-r1"} {
				cfg.BinaryPackagePath = signedLifecyclePackageAt(t, key, prefix, api, version, "0", binaryOrderState, "pretend", "setup", "preinst", "postinst", "prerm", "postrm")
				cfg.AllowLiveUpgrade = old != "" && old != version
				cfg.AllowLiveReplacement = old == version
				target := "=app-misc/demo-" + version
				trace = nil
				if err := PreflightBinaryPackage(target, cfg); err != nil {
					t.Fatal(err)
				}
				if len(trace) != 0 {
					t.Fatalf("preflight executed %v", trace)
				}
				if err := InstallBinaryPackage(t.Context(), target, cfg); err != nil {
					t.Fatal(err)
				}
				want := []string{"pkg_pretend", "pkg_setup", "pkg_preinst"}
				fmt.Fprintf(&order, "pre %s:0 [%s]\n", version, old)
				if old != "" {
					want = append(want, "pkg_prerm", "pkg_postrm")
					fmt.Fprintf(&order, "prerm %s:0 [%s]\npostrm %s:0 [%s]\n", old, version, old, version)
				}
				want = append(want, "pkg_postinst")
				fmt.Fprintf(&order, "post %s:0 [%s]\n", version, old)
				if !reflect.DeepEqual(trace, want) {
					t.Fatalf("%s to %s: dispatched %v, want %v", old, version, trace, want)
				}
				got, err := os.ReadFile(filepath.Join(cfg.RootDir, prefix, "order"))
				if err != nil || string(got) != order.String() {
					t.Fatalf("hook order %q, want %q: %v", got, order.String(), err)
				}
				old = version
			}
		})
	}
}

func TestPMSBinarySlotMoveOrder(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "move@example.invalid")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg := signedLifecycleConfig(t, key)
			setLifecycleProfile(t, cfg, api, unsetLifecycle)
			for i, pair := range [][2]string{{"2-r1", "1"}, {"3", "2"}, {"2-r1", "2"}} {
				v, slot := pair[0], pair[1]
				cfg.BinaryPackagePath = signedLifecyclePackage(t, key, api, v, slot, binaryOrderState, "pretend", "setup", "preinst", "postinst", "prerm", "postrm")
				if i == 2 {
					cfg.AllowLiveReplacement = true
					cfg.AlsoReplacesSlot = "1"
				}
				if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-"+v, cfg); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(filepath.Join(cfg.RootDir, "order"))
			want := "pre 2-r1:1 []\npost 2-r1:1 []\npre 3:2 []\npost 3:2 []\npre 2-r1:2 [2-r1 3]\nprerm 2-r1:1 [2-r1]\npostrm 2-r1:1 [2-r1]\nprerm 3:2 [2-r1]\npostrm 3:2 [2-r1]\npost 2-r1:2 [2-r1 3]\n"
			if err != nil || string(data) != want {
				t.Fatalf("phase order %q: %v", data, err)
			}
		})
	}
}

func TestBinaryLifecycleRefusal(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "trusted@example.invalid")
	const target = "=app-misc/demo-1"
	for _, tc := range []string{"wrong-key", "unsigned-policy", "missing-function", "pretend", "setup"} {
		t.Run(tc, func(t *testing.T) {
			cfg := signedLifecycleConfig(t, key)
			signer := key
			state := "pkg_pretend () { :; }\npkg_setup () { :; }\n"
			switch tc {
			case "wrong-key":
				signer = testgpg.New(t, "other@example.invalid")
			case "unsigned-policy":
				cfg.BinaryPackageRequireSignature = false
			case "missing-function":
				state = "pkg_pretend () { :; }\n"
			default:
				state = strings.Replace(state, "pkg_"+tc+" () { :;", "pkg_"+tc+" () { die rejected;", 1)
			}
			cfg.BinaryPackagePath = signedLifecyclePackage(t, signer, "9", "1", "0", state, "pretend", "setup")
			var phases []string
			cfg.OnPhaseStart = func(phase string) { phases = append(phases, phase) }
			err := PreflightBinaryPackage(target, cfg)
			if (tc == "wrong-key" || tc == "unsigned-policy") && err == nil {
				t.Fatal("preflight admitted untrusted hook")
			}
			if len(phases) > 0 {
				t.Fatalf("preflight dispatched %v", phases)
			}
			err = InstallBinaryPackage(t.Context(), target, cfg)
			if err == nil {
				t.Fatal("invalid install succeeded")
			}
			if tc == "wrong-key" || tc == "unsigned-policy" {
				if len(phases) > 0 {
					t.Fatalf("untrusted code ran: %v", phases)
				}
			} else if len(phases) == 0 || tc == "pretend" && len(phases) != 1 {
				t.Fatalf("unexpected phases %v: %v", phases, err)
			}
			if _, err := os.Stat(filepath.Join(cfg.VdbDir, "app-misc/demo-1")); !os.IsNotExist(err) {
				t.Fatalf("installed rejected binary: %v", err)
			}
		})
	}
}

func TestBinaryReplacementRollback(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "rollback@example.invalid")
	for _, tc := range []string{"prerm", "postrm", "incompatible", "missing-state", "damaged", "mismatched"} {
		t.Run(tc, func(t *testing.T) {
			cfg := signedLifecycleConfig(t, key)
			source := `pkg_setup () { saved=from_setup; }
pkg_prerm () { [[ $saved == from_setup ]] || die "lost setup"; @prerm@; }
pkg_postrm () { @postrm@; }
`
			for _, phase := range []string{"prerm", "postrm"} {
				command := ":"
				if phase == tc {
					command = "die rejected"
				}
				source = strings.Replace(source, "@"+phase+"@", command, 1)
			}
			cfg.BinaryPackagePath = signedLifecyclePackage(t, key, "8", "1", "0", source, "setup", "prerm", "postrm")
			if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(cfg.VdbDir, "app-misc/demo-1")
			switch tc {
			case "incompatible":
				if err := os.WriteFile(filepath.Join(old, "ARISE_PHASE_ENV_ABI"), []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
			case "missing-state":
				if err := os.Remove(filepath.Join(old, "environment.bz2")); err != nil {
					t.Fatal(err)
				}
			case "damaged":
				if err := os.WriteFile(filepath.Join(old, "environment.bz2"), []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
			case "mismatched":
				if err := os.WriteFile(filepath.Join(old, "DEFINED_PHASES"), []byte("setup"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			cfg.BinaryPackagePath = signedLifecyclePackage(t, key, "9", "2", "0", "pkg_preinst () { echo new > \"$D/new\"; }\n", "preinst")
			cfg.AllowLiveUpgrade = true
			var phases []string
			cfg.OnPhaseStart = func(phase string) { phases = append(phases, phase) }
			const target = "=app-misc/demo-2"
			failHook := tc == "prerm" || tc == "postrm"
			if err := PreflightBinaryPackage(target, cfg); (err == nil) != failHook {
				t.Fatalf("preflight error %v", err)
			}
			err := InstallBinaryPackage(t.Context(), target, cfg)
			if err == nil {
				t.Fatal("ignored predecessor failure")
			}
			if failHook {
				if len(phases) == 0 || phases[len(phases)-1] != "pkg_"+tc || !strings.Contains(err.Error(), "rejected") {
					t.Fatalf("phases %v: %v", phases, err)
				}
			} else if len(phases) != 0 {
				t.Fatalf("started %v despite invalid predecessor", phases)
			}
			if _, err := os.Stat(filepath.Join(old, "CONTENTS")); err != nil {
				t.Fatalf("old VDB lost: %v", err)
			}
			for _, path := range []string{filepath.Join(cfg.RootDir, "new"), filepath.Join(cfg.VdbDir, "app-misc/demo-2")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("replacement retained %s: %v", path, err)
				}
			}
		})
	}
}

// Exercise the worker's real build-only snapshot. Sign the generated
// metadata and image with a disposable test key before switching roots.
func TestPMSBinaryBuildOrder(t *testing.T) {
	testBinaryBuildOrder(t, "")
}

func TestPMSPrefixBinaryBuildOrder(t *testing.T) {
	testBinaryBuildOrder(t, "/opt/test prefix")
}

func testBinaryBuildOrder(t *testing.T, prefix string) {
	t.Parallel()
	key := testgpg.New(t, "roundtrip@example.invalid")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg, eb := prefixFixture(t)
			cfg.EPrefix = prefix
			cfg.VdbDir = filepath.Join(cfg.RootDir, prefix, "var/db/pkg")
			cfg.BuildOnly, cfg.BuildPackage = true, true
			cfg.PackageDir = t.TempDir()
			source := "EAPI=" + api + `
SLOT=0
S=$WORKDIR
pkg_pretend() {
	[[ $MERGE_TYPE == buildonly || $MERGE_TYPE == binary ]] || die "bad pretend type $MERGE_TYPE"
	leaked=yes
}
pkg_setup() {
	[[ ! ${leaked+x} ]] || die "pretend leaked"
	if [[ $MERGE_TYPE == binary ]]; then
		[[ $saved == built ]] || die "missing build state"
		saved=installing
	else
		[[ $MERGE_TYPE == buildonly ]] || die "bad setup type"
		saved=building
	fi
}
src_install() {
	[[ $saved == building ]] || die "unexpected src_install"
	echo payload > payload
	insinto /usr/share
	doins payload
	saved=built
}
pkg_preinst() {
	[[ $saved == installing && $MERGE_TYPE == binary ]] || die "bad preinst"
	[[ $ED == "$D$EPREFIX" && $(<"$ED/usr/share/payload") == payload ]] || die "wrong ED"
	saved=prepared
}
pkg_postinst() {
	[[ $saved == prepared && $MERGE_TYPE == binary ]] || die "bad postinst"
	[[ $EROOT == "$ROOT$EPREFIX" ]] || die "wrong EROOT"
	cp "$EROOT/usr/share/payload" "$EROOT/observed" || die
}
`
			if err := os.WriteFile(eb, []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			const target = "=app-misc/probe-1"
			var phases []string
			cfg.OnPhaseStart = func(phase string) { phases = append(phases, phase) }
			if err := PreflightPackageContext(t.Context(), target, &cfg); err != nil {
				t.Fatal(err)
			}
			if err := RebuildPackage(t.Context(), target, &cfg); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(phases, " "); got != "pkg_pretend pkg_setup src_unpack src_prepare src_configure src_compile src_test src_install" {
				t.Fatalf("build-only sequence %s", got)
			}
			if err := os.Remove(eb); err != nil {
				t.Fatal(err)
			}
			dst := signedLifecycleConfig(t, key)
			dst.EPrefix = prefix
			dst.BrootDir = t.TempDir()
			dst.VdbDir = filepath.Join(dst.RootDir, prefix, "var/db/pkg")
			dst.BinaryPackagePath = signBuiltPackage(t, key, &cfg, "probe-1")
			phases = nil
			dst.OnPhaseStart = cfg.OnPhaseStart
			if err := InstallBinaryPackage(t.Context(), target, dst); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(phases, " "); got != "pkg_pretend pkg_setup pkg_preinst pkg_postinst" {
				t.Fatalf("install sequence %s", got)
			}
			got, err := os.ReadFile(filepath.Join(dst.RootDir, prefix, "observed"))
			if err != nil || string(got) != "payload\n" {
				t.Fatalf("installed payload %q: %v", got, err)
			}
		})
	}
}

func TestBinaryRemovalSnapshot(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "snapshot@example.invalid")
	cfg := signedLifecycleConfig(t, key)
	cfg.BinaryPackagePath = signedLifecyclePackage(t, key, "8", "1", "0", `pkg_prerm () {
	echo "original $PVR $REPLACED_BY_VERSION" > "$ROOT/ran"
}
`, "prerm")
	if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg); err != nil {
		t.Fatal(err)
	}
	old := binaryPredecessor{path: filepath.Join(cfg.VdbDir, "app-misc/demo-1")}
	if err := old.inspect(true); err != nil {
		t.Fatal(err)
	}
	// Replace the VDB bytes after the execution-time inspection. The
	// worker must only use the already checked snapshot for this removal.
	if err := os.WriteFile(filepath.Join(old.path, "environment.bz2"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	var hooks merge.SlotReplacement
	l, err := cfg.binaryRemovalHooks(t.Context(), old, "2", &hooks)
	if err != nil {
		t.Fatal(err)
	}
	if l == nil {
		t.Fatal("missing removal lifecycle")
	}
	defer l.Close()
	if hooks.BeforeRemoval == nil || hooks.AfterRemoval != nil {
		t.Fatal("wrong removal functions")
	}
	if err := hooks.BeforeRemoval(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(cfg.RootDir, "ran"))
	if err != nil || string(got) != "original 1 2\n" {
		t.Fatalf("hook wrote %q: %v", got, err)
	}
}

func TestPrefixBinaryImageBoundary(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "offset@example.invalid")
	for _, stage := range []string{"archive", "preinst"} {
		t.Run(stage, func(t *testing.T) {
			cfg := signedLifecycleConfig(t, key)
			cfg.EPrefix = "/opt/test prefix"
			cfg.BrootDir = t.TempDir()
			cfg.VdbDir = filepath.Join(cfg.RootDir, cfg.EPrefix, "var/db/pkg")
			cfg.BinaryPackagePath = filepath.Join(t.TempDir(), "probe-1.gpkg.tar")
			image := t.TempDir()
			if stage == "archive" {
				if err := os.WriteFile(filepath.Join(image, "outside"), []byte("bad"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			state := phaseproto.SavedEnvironmentMarker + "\n" + phaseproto.SavedLifecyclePrefix + " pkg_preinst\nEAPI=8\n" +
				"pkg_preinst () { echo bad > \"$D/outside\" || die; }\n"
			meta, err := encodeBinaryMetadata(map[string]string{
				"CATEGORY": "app-misc", "PF": "probe-1", "SLOT": "0", "EAPI": "8", "repository": "test",
				"EPREFIX": cfg.EPrefix, "ARISE_PHASE_ENV_ABI": portage.PhaseEnvironmentABI,
				"DEFINED_PHASES": "preinst", "probe-1.ebuild": "EAPI=8\nSLOT=0\n",
			}, []byte(state))
			if err != nil {
				t.Fatal(err)
			}
			if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: cfg.BinaryPackagePath, Basename: "probe-1", ImageRoot: image, Metadata: meta, SignManifest: key.Sign}); err != nil {
				t.Fatal(err)
			}
			var called bool
			cfg.OnPhaseStart = func(name string) { called = name == "pkg_preinst" }
			err = InstallBinaryPackage(t.Context(), "=app-misc/probe-1", cfg)
			if err == nil || !strings.Contains(err.Error(), "outside EPREFIX") || called != (stage == "preinst") {
				t.Fatalf("preinst called %v, refusal %v", called, err)
			}
			for _, path := range []string{filepath.Join(cfg.RootDir, "outside"), filepath.Join(cfg.VdbDir, "app-misc/probe-1")} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Errorf("unexpected write %q: %v", path, err)
				}
			}
		})
	}
}

// A binary brings a build-time environment into a new shell. Check both
// the incoming archive and the state subsequently loaded for replacement.
func TestPMSBinaryStartup(t *testing.T) {
	t.Parallel()
	key := testgpg.New(t, "startup@example.invalid")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Parallel()
			cfg := signedLifecycleConfig(t, key)
			level := map[string]string{"7": "4.2", "8": "5.0", "9": "5.3"}[api]
			body := strings.ReplaceAll(`
export BASH_COMPAT=4.1 GZIP=old GREP_OPTIONS=old ORDINARY=archive
verify_shell() {
	[[ $BASH_COMPAT == LEVEL && ! $(declare -p BASH_COMPAT) =~ ^declare\ -[^[:space:]]*x ]] || die "wrong Bash compatibility"
	[[ ! -v GZIP && ! -v GREP_OPTIONS ]] || die "stale tool controls"
	[[ $(printenv ORDINARY) == "$1" ]] || die "lost $1 export"
	echo "$EBUILD_PHASE:$ORDINARY" >> "$EROOT/checks" || die "record phase"
}
pkg_setup() { verify_shell archive; export ORDINARY=setup; }
pkg_preinst() { verify_shell setup; export ORDINARY=preinst; }
pkg_postinst() { verify_shell preinst; export ORDINARY=postinst; }
pkg_prerm() { verify_shell postinst; export ORDINARY=prerm; }
pkg_postrm() { verify_shell prerm; }
`, "LEVEL", level)
			cfg.BinaryPackagePath = signedLifecyclePackage(t, key, api, "1", "0", body, "setup", "preinst", "postinst", "prerm", "postrm")
			if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg); err != nil {
				t.Fatal(err)
			}
			cfg.AllowLiveUpgrade = true
			cfg.BinaryPackagePath = signedLifecyclePackage(t, key, api, "2", "0", "pkg_setup() { :; }\n", "setup")
			if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-2", cfg); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(cfg.RootDir, "checks"))
			if err != nil || string(got) != "setup:archive\npreinst:setup\npostinst:preinst\nprerm:postinst\npostrm:prerm\n" {
				t.Fatalf("phase state %q, %v", got, err)
			}
		})
	}
}

func signBuiltPackage(t *testing.T, key testgpg.Key, cfg *RebuildConfig, pf string) string {
	t.Helper()
	index, err := binpkg.ReadPackagesIndex(filepath.Join(cfg.PackageDir, "Packages"))
	if err != nil || len(index.Packages) != 1 {
		t.Fatalf("index %v: %v", index, err)
	}
	path := filepath.Join(cfg.PackageDir, index.Packages[0]["PATH"])
	meta, err := binpkg.ReadMetadata(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	image := t.TempDir()
	if err := binpkg.Extract(t.Context(), path, image); err != nil {
		t.Fatal(err)
	}
	signed := filepath.Join(t.TempDir(), pf+".gpkg.tar")
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: signed, Basename: pf, ImageRoot: image, Metadata: meta, SignManifest: key.Sign}); err != nil {
		t.Fatal(err)
	}
	return signed
}
