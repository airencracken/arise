package phaseproto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSRootNormalization(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			dir := t.TempDir()
			eb := filepath.Join(dir, "pkg-1.ebuild")
			body := `src_compile() {
	[[ -z $ROOT && -z $EROOT && -z $SYSROOT && -z $ESYSROOT && -z $BROOT ]] || die "slash leaked: $ROOT|$EROOT|$SYSROOT|$ESYSROOT|$BROOT"
	[[ $D != */ && $D == "$ED" ]] || die "incorrect D or ED"
}`
			if err := os.WriteFile(eb, []byte("EAPI="+eapi+"\n"+body), 0644); err != nil {
				t.Fatal(err)
			}
			req := Request{Protocol: Version, ID: "native", Command: "run_phase", Phase: "src_compile", EAPI: eapi, Ebuild: eb,
				ImageDir: dir + "/", RootDir: "/", SysrootDir: "/", BrootDir: "/"}
			runPrefixWorker(t, req)
		})
	}
}

func runPrefixWorker(t *testing.T, req Request) {
	t.Helper()
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	events, err := runWorkerCommand(exec.CommandContext(t.Context(), "bash", "--noprofile", "--norc", "-c", bashWorker), req)
	if err != nil {
		t.Fatalf("%s: %v: %v", req.ID, err, events)
	}
}

func TestPrefixPackageEnvCannotChangeTarget(t *testing.T) {
	for _, key := range []string{"EPREFIX", "ESYSROOT", "EROOT"} {
		if _, err := mergePackageEnvironment(map[string]string{key: "/different"}, nil); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("accepted %s override: %v", key, err)
		}
	}
}

func TestPrefixRejectsEscapingImage(t *testing.T) {
	image, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(image, "opt")); err != nil {
		t.Fatal(err)
	}
	req := Request{Protocol: Version, ID: "test", Command: "run_phase", EAPI: "9", Phase: "src_install", Ebuild: "/test.ebuild", EPrefix: "/opt/gentoo", ImageDir: image}
	if err := req.preparePrefixImage(); err == nil {
		t.Fatal("followed symlink outside image")
	}
	if _, err := os.Stat(filepath.Join(outside, "gentoo")); !os.IsNotExist(err) {
		t.Fatal("escaped staging")
	}
	for _, value := range []string{"relative", "/a/../../b", "/prefix\n", "/prefix\x00"} {
		req.EPrefix = value
		if err := req.Validate(); err == nil || !strings.Contains(err.Error(), "EPREFIX") {
			t.Fatalf("invalid offset %q: %v", value, err)
		}
	}
}

func TestPrefixIsolatedRoots(t *testing.T) {
	dir := t.TempDir()
	request := Request{RootDir: dir, SysrootDir: dir + "/", BrootDir: "/", EPrefix: "/opt/gentoo", EAPI: "9", Ebuild: "/pkg-1.ebuild"}
	_, mapped, err := isolatedBashCommand(t.Context(), request, true)
	if err != nil {
		t.Fatal(err)
	}
	got := mapped.PathVariables()
	if got["EROOT"] != "/run/arise/root/opt/gentoo" || got["ESYSROOT"] != got["EROOT"] || got["BROOT"] != "" {
		t.Fatalf("sandbox lost root relationship: %v", got)
	}
}
