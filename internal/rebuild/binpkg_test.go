package rebuild

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
)

func TestInstallBinaryPackageGPKG(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(filepath.Join(image, "usr", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "usr", "bin", "demo"), []byte("payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"demo.conf", "masked.conf"} {
		path := filepath.Join(image, "etc", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("packaged"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	packagePath := filepath.Join(base, "demo.gpkg.tar")
	metadata := map[string][]byte{
		"CATEGORY": []byte("app-misc\n"), "PF": []byte("demo-1\n"),
		"SLOT": []byte("0\n"), "EAPI": []byte("8\n"),
		"USE": []byte("feature\n"), "IUSE": []byte("feature\n"),
	}
	if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{
		Path: packagePath, Basename: "demo-1", ImageRoot: image, Metadata: metadata,
	}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"demo.conf", "masked.conf"} {
		if err := os.WriteFile(filepath.Join(root, "etc", name), []byte("local"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var boundaryEvents []string
	cfg := &RebuildConfig{
		BinaryPackagePath: packagePath,
		RootDir:           root, VdbDir: filepath.Join(root, "var", "db", "pkg"),
		WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal"),
		PortageConfig: &portage.Config{MakeConf: map[string]string{
			"CONFIG_PROTECT": "/etc", "CONFIG_PROTECT_MASK": "/etc/masked.conf",
		}},
		BeginMutation: func(context.Context) (func() error, error) {
			if _, err := os.Stat(filepath.Join(root, "usr", "bin", "demo")); !os.IsNotExist(err) {
				t.Fatalf("payload reached ROOT before mutation boundary: %v", err)
			}
			images, err := filepath.Glob(filepath.Join(base, "work", "binary-demo-*"))
			if err != nil || len(images) != 1 {
				t.Fatalf("prepared binary image = %v, %v", images, err)
			}
			boundaryEvents = append(boundaryEvents, "begin")
			return func() error {
				boundaryEvents = append(boundaryEvents, "release")
				return nil
			}, nil
		},
		OnTransactionCommit: func(error) error {
			if _, err := os.Stat(filepath.Join(root, "usr", "bin", "demo")); err != nil {
				t.Fatalf("transaction callback ran before payload commit: %v", err)
			}
			boundaryEvents = append(boundaryEvents, "record")
			return nil
		},
	}
	info, err := binpkg.ReadInfo(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	expected := info.SelectionSHA256()
	info.RuntimeDeps.RDepend = "dev-libs/missing"
	cfg.BinaryMetadataSHA256 = info.SelectionSHA256()
	if err := PreflightBinaryPackage("=app-misc/demo-1", cfg); err == nil || !strings.Contains(err.Error(), "metadata changed") {
		t.Fatalf("accepted dependency drift in preflight: %v", err)
	}
	if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg); err == nil || !strings.Contains(err.Error(), "metadata changed") || len(boundaryEvents) != 0 {
		t.Fatalf("accepted dependency drift: %v %v", err, boundaryEvents)
	}
	cfg.BinaryMetadataSHA256 = expected
	if err := InstallBinaryPackage(context.Background(), "=app-misc/demo-1", cfg); err != nil {
		t.Fatalf("InstallBinaryPackage: %v", err)
	}
	payload, err := os.ReadFile(filepath.Join(root, "usr", "bin", "demo"))
	if err != nil || string(payload) != "payload" {
		t.Fatalf("installed payload = %q, %v", payload, err)
	}
	for name, want := range map[string]string{"demo.conf": "local", "._cfg0000_demo.conf": "packaged", "masked.conf": "packaged"} {
		got, err := os.ReadFile(filepath.Join(root, "etc", name))
		if err != nil || string(got) != want {
			t.Errorf("binary config %s = %q, %v; want %q", name, got, err, want)
		}
	}
	wantBoundaryEvents := []string{"begin", "record", "release"}
	if strings.Join(boundaryEvents, ",") != strings.Join(wantBoundaryEvents, ",") {
		t.Fatalf("mutation boundary events = %v, want %v", boundaryEvents, wantBoundaryEvents)
	}
	for name, want := range map[string]string{"CATEGORY": "app-misc", "PF": "demo-1", "SLOT": "0", "EAPI": "8"} {
		got, err := os.ReadFile(filepath.Join(cfg.VdbDir, "app-misc", "demo-1", name))
		if err != nil || strings.TrimSpace(string(got)) != want {
			t.Fatalf("VDB %s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestInstallBinaryPackageRejectsIdentityMismatchAtomically(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(image, 0o755); err != nil {
		t.Fatal(err)
	}
	packagePath := filepath.Join(base, "demo.gpkg.tar")
	if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{
		Path: packagePath, Basename: "demo-1", ImageRoot: image,
		Metadata: map[string][]byte{
			"CATEGORY": []byte("app-misc\n"), "PF": []byte("demo-1\n"),
			"SLOT": []byte("0\n"), "EAPI": []byte("8\n"),
		},
	}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	cfg := &RebuildConfig{
		BinaryPackagePath: packagePath,
		RootDir:           root, VdbDir: filepath.Join(root, "var", "db", "pkg"),
		WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal"),
	}
	err := InstallBinaryPackage(context.Background(), "=app-misc/other-1", cfg)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("identity mismatch error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "usr")); !os.IsNotExist(statErr) {
		t.Fatalf("ROOT mutated after rejected package: %v", statErr)
	}
}

func TestPublishBuiltGPKGRequiresPackageDirectory(t *testing.T) {
	_, err := publishBuiltGPKG(context.Background(), &RebuildConfig{}, nil, "app-misc", "demo-1", t.TempDir(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "PKGDIR") {
		t.Fatalf("publish error = %v", err)
	}
}

func TestPublishBuiltGPKGRoundTrip(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(filepath.Join(image, "usr", "share"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "usr", "share", "demo"), []byte("built"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &RebuildConfig{PackageDir: filepath.Join(base, "packages")}
	path, err := publishBuiltGPKG(context.Background(), cfg, nil, "app-misc", "demo-1", image, map[string]string{
		"CATEGORY": "app-misc", "PF": "demo-1", "SLOT": "0", "EAPI": "8",
	}, []byte("export USE='feature'\n"))
	if err != nil {
		t.Fatalf("publishBuiltGPKG: %v", err)
	}
	if path != filepath.Join(cfg.PackageDir, "app-misc", "demo", "demo-1-1.gpkg.tar") {
		t.Fatalf("published path = %s", path)
	}
	metadata, err := binpkg.ReadMetadata(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(metadata["environment.bz2"]) == 0 {
		t.Fatal("published package omitted environment.bz2")
	}
	extracted := filepath.Join(base, "extracted")
	if err := binpkg.Extract(context.Background(), path, extracted); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(extracted, "usr", "share", "demo"))
	if err != nil || string(got) != "built" {
		t.Fatalf("round-trip payload = %q, %v", got, err)
	}
	index, err := binpkg.ReadPackagesIndex(filepath.Join(cfg.PackageDir, "Packages"))
	if err != nil || len(index.Packages) != 1 || index.Packages[0]["BUILD_ID"] != "1" {
		t.Fatalf("published index = %#v, %v", index, err)
	}
}

func TestPublishBuiltGPKGSerializesBuildIDsAndIndex(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(image, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &RebuildConfig{PackageDir: filepath.Join(base, "packages")}
	metadata := map[string]string{"CATEGORY": "app-misc", "PF": "demo-1", "SLOT": "0", "EAPI": "8"}
	const count = 8
	paths := make(chan string, count)
	errors := make(chan error, count)
	var group sync.WaitGroup
	for i := 0; i < count; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			path, err := publishBuiltGPKG(context.Background(), cfg, nil, "app-misc", "demo-1", image, metadata, nil)
			paths <- path
			errors <- err
		}()
	}
	group.Wait()
	close(paths)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	unique := map[string]bool{}
	for path := range paths {
		unique[path] = true
	}
	if len(unique) != count {
		t.Fatalf("unique package paths = %d, want %d", len(unique), count)
	}
	index, err := binpkg.ReadPackagesIndex(filepath.Join(cfg.PackageDir, "Packages"))
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Packages) != count {
		t.Fatalf("indexed packages = %d, want %d", len(index.Packages), count)
	}
	for _, entry := range index.Packages {
		if _, err := os.Stat(filepath.Join(cfg.PackageDir, filepath.FromSlash(entry["PATH"]))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPublishBuiltGPKGRejectsCorruptIndexBeforeArtifact(t *testing.T) {
	base := t.TempDir()
	pkgdir := filepath.Join(base, "packages")
	if err := os.MkdirAll(pkgdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgdir, "Packages"), []byte("not an index\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := publishBuiltGPKG(context.Background(), &RebuildConfig{PackageDir: pkgdir}, nil, "app-misc", "demo-1", filepath.Join(base, "image"), map[string]string{}, nil)
	if err == nil {
		t.Fatal("corrupt Packages index accepted")
	}
	if matches, _ := filepath.Glob(filepath.Join(pkgdir, "app-misc", "demo", "*.gpkg.tar")); len(matches) != 0 {
		t.Fatalf("artifacts published: %v", matches)
	}
}

func TestInstallBinaryPackageRequiredSignatureFailsBeforeMutation(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.MkdirAll(image, 0o755); err != nil {
		t.Fatal(err)
	}
	packagePath := filepath.Join(base, "demo.gpkg.tar")
	if err := binpkg.CreateGPKG(context.Background(), binpkg.GPKGCreateRequest{Path: packagePath, Basename: "demo-1", ImageRoot: image, Metadata: map[string][]byte{"CATEGORY": []byte("app-misc\n"), "PF": []byte("demo-1\n"), "SLOT": []byte("0\n"), "EAPI": []byte("8\n")}}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	err := InstallBinaryPackage(context.Background(), "=app-misc/demo-1", &RebuildConfig{BinaryPackagePath: packagePath, BinaryPackageRequireSignature: true, RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work")})
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("signature error = %v", err)
	}
	if _, statErr := os.Stat(root); !os.IsNotExist(statErr) {
		t.Fatalf("ROOT mutated: %v", statErr)
	}
}

func TestInstallPortageGeneratedBinary(t *testing.T) {
	t.Parallel()
	testPortageCodecs(t, "")
}

func TestInstallPortagePrefixBinary(t *testing.T) {
	t.Parallel()
	testPortageCodecs(t, "/opt/test prefix")
}

func testPortageCodecs(t *testing.T, prefix string) {
	for _, codec := range []string{"zstd", "gzip", "bzip2", "xz", "lz4", "lzip", "lzop", "none"} {
		t.Run(codec, func(t *testing.T) {
			if codec != "none" {
				if _, err := exec.LookPath(codec); err != nil {
					t.Skipf("missing compressor %s", codec)
				}
			}
			installPortageGeneratedBinary(t, codec, prefix)
		})
	}
}

func installPortageGeneratedBinary(t *testing.T, codec, prefix string) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python unavailable")
	}
	if err := exec.Command(python, "-c", "import importlib.util,sys; sys.exit(importlib.util.find_spec('portage') is None)").Run(); err != nil {
		t.Skip("Portage Python module unavailable")
	}
	base := t.TempDir()
	image := filepath.Join(base, "image")
	root := filepath.Join(base, "target")
	for _, dir := range []string{filepath.Join(image, prefix, "usr/share"), filepath.Join(base, "etc/portage"), root} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(image, prefix, "usr/share/my file"), []byte("from portage"), 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "my-test-1-r2.gpkg.tar")
	script := `import portage, sys
from portage.gpkg import gpkg
s = portage.config(clone=portage.settings)
s['BINPKG_COMPRESS'] = sys.argv[3]
s['MAKEOPTS'] = '-j1'
s['PORTAGE_BZIP2_COMMAND'] = 'bzip2'
p = gpkg(s, basename='my-test-1-r2', gpkg_file=sys.argv[1], verify_signature=False)
meta = {'CATEGORY':b'app-test\n', 'PF':b'my-test-1-r2\n', 'SLOT':b'0/2\n', 'EAPI':b'8\n', 'repository':b'gentoo\n', 'USE':b'foo\n', 'IUSE':b'foo\n', 'RDEPEND':b'app-misc/example\n'}
if sys.argv[4]:
    meta['EPREFIX'] = (sys.argv[4] + '\n').encode()
p.compress(sys.argv[2], meta)
`
	cmd := exec.CommandContext(t.Context(), python, "-c", script, path, image, codec, prefix)
	cmd.Env = append(os.Environ(), "PORTAGE_CONFIGROOT="+base)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create GPKG: %v %s", err, data)
	}
	pkg, err := binpkg.ReadGPKG(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if pkg.ImageCodec != codec && !(codec == "none" && pkg.ImageCodec == "") {
		t.Fatalf("Portage produced %q for %q", pkg.ImageCodec, codec)
	}
	// A Prefix normally uses the running host for BROOT. Give each
	// disposable install its own build host and phase lock.
	cfg := &RebuildConfig{
		BinaryPackagePath: path, RootDir: root, EPrefix: prefix, PhaseProtocol: prefix != "",
		BrootDir: t.TempDir(), VdbDir: filepath.Join(root, prefix, "var/db/pkg"),
		WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal"), SelectedSlot: "0/2",
	}
	const target = "=app-test/my-test-1-r2"
	cfg.BinaryPackageRequireSignature = true
	if err := PreflightBinaryPackage(target, cfg); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Errorf("unsigned preflight: %v", err)
	}
	cfg.BinaryPackageRequireSignature = false
	cfg.SelectedSlot = "0/3"
	if err := PreflightBinaryPackage(target, cfg); err == nil || !strings.Contains(err.Error(), "slot") {
		t.Errorf("wrong subslot preflight: %v", err)
	}
	cfg.SelectedSlot = "0/2"
	if err := PreflightBinaryPackage(target, cfg); err != nil {
		t.Fatal(err)
	}
	if err := InstallBinaryPackage(t.Context(), target, cfg); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, prefix, "usr/share/my file")); err != nil || string(data) != "from portage" {
		t.Fatalf("image %s %v", data, err)
	}
	for key, want := range map[string]string{"SLOT": "0/2", "USE": "foo", "RDEPEND": "app-misc/example", "repository": "gentoo", "CONTENTS": "obj " + prefix + "/usr/share/my file "} {
		data, err := os.ReadFile(filepath.Join(cfg.VdbDir, "app-test/my-test-1-r2", key))
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s=%q %v", key, data, err)
		}
	}
}

func TestBinarySelectionImplicitSubslot(t *testing.T) {
	info := &binpkg.BinPkgInfo{Slot: "3.14"}
	for _, want := range []string{"3.14", "3.14/3.14"} {
		if err := checkBinarySelection(info, want); err != nil {
			t.Error(err)
		}
	}
	if err := checkBinarySelection(info, "3.14/3.13"); err == nil {
		t.Error("accepted incompatible subslot")
	}
}

func TestBinaryReinstallKeepsNeededLibraryAndDropsObsoleteFiles(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	cfg := &RebuildConfig{
		RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"),
		WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal"),
		PortageConfig: &portage.Config{MakeConf: map[string]string{"FEATURES": "preserve-libs"}},
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	install := func(name string, files []string, needed string) {
		t.Helper()
		image := filepath.Join(base, name)
		for _, file := range files {
			write(filepath.Join(image, "usr/lib", file), file)
		}
		cfg.BinaryPackagePath = filepath.Join(base, name+".gpkg.tar")
		metadata := map[string][]byte{"CATEGORY": []byte("dev-libs\n"), "PF": []byte("demo-1\n"), "SLOT": []byte("0\n"), "EAPI": []byte("8\n"), "NEEDED.ELF.2": []byte(needed)}
		if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: cfg.BinaryPackagePath, Basename: "demo-1", ImageRoot: image, Metadata: metadata}); err != nil {
			t.Fatal(err)
		}
		if err := InstallBinaryPackage(t.Context(), "=dev-libs/demo-1", cfg); err != nil {
			t.Fatal(err)
		}
	}
	install("old", []string{"libdemo.so.1", "obsolete"}, "X86_64;/usr/lib/libdemo.so.1;libdemo.so.1;;;x86_64\n")
	consumer := filepath.Join(cfg.VdbDir, "app-misc/consumer-1")
	write(filepath.Join(consumer, "CONTENTS"), "")
	write(filepath.Join(consumer, "NEEDED.ELF.2"), "X86_64;/usr/bin/tool;;;libdemo.so.1;x86_64\n")
	cfg.AllowLiveReplacement = true
	install("new", []string{"libdemo.so.2"}, "X86_64;/usr/lib/libdemo.so.2;libdemo.so.2;;;x86_64\n")
	if _, err := os.Lstat(filepath.Join(root, "usr/lib/obsolete")); !os.IsNotExist(err) {
		t.Fatalf("obsolete path: %v", err)
	}
	contents, err := os.ReadFile(filepath.Join(cfg.VdbDir, "dev-libs/demo-1/CONTENTS"))
	if err != nil {
		t.Fatal(err)
	}
	for _, lib := range []string{"libdemo.so.1", "libdemo.so.2"} {
		data, err := os.ReadFile(filepath.Join(root, "usr/lib", lib))
		if err != nil || string(data) != lib || !strings.Contains(string(contents), "/usr/lib/"+lib+" ") {
			t.Fatalf("%s: %v, CONTENTS=%s", lib, err, contents)
		}
	}
}

// A power loss after the archive is synced but before Packages is replaced
// leaves a valid file whose build ID is absent from the old index.
func TestPublishBuiltGPKGPreservesUnindexedArchive(t *testing.T) {
	cfg := &RebuildConfig{PackageDir: t.TempDir()}
	image := t.TempDir()
	if err := os.WriteFile(filepath.Join(image, "payload"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := map[string]string{"CATEGORY": "app-misc", "PF": "demo-1", "SLOT": "0", "EAPI": "8"}
	build := func() string {
		path, err := publishBuiltGPKG(t.Context(), cfg, nil, "app-misc", "demo-1", image, meta, nil)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := build()
	prior, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cfg.PackageDir, "Packages")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "payload"), []byte("second"), 0600); err != nil {
		t.Fatal(err)
	}
	second := build()
	if data, err := os.ReadFile(first); err != nil || !bytes.Equal(data, prior) || second == first {
		t.Fatalf("lost previous build %s, published %s, %v", first, second, err)
	}
	idx, err := binpkg.ReadPackagesIndex(filepath.Join(cfg.PackageDir, "Packages"))
	if err != nil || len(idx.Packages) != 1 || idx.Packages[0]["BUILD_ID"] != "2" {
		t.Fatalf("bad index: %+v %v", idx, err)
	}
}

// A cache update can replace the same build with identical metadata and a
// different payload. The installation must use the bytes it already checked.
func TestInstallBinaryPackageSnapshot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	path := filepath.Join(base, "demo.gpkg.tar")
	cfg := &RebuildConfig{
		RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), BinaryPackagePath: path,
		WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal"),
	}
	image := t.TempDir()
	publish := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(image, "payload"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{
			Path: path, Basename: "demo-1", ImageRoot: image,
			Metadata: map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-1"), "SLOT": []byte("0"), "EAPI": []byte("9")},
		}); err != nil {
			t.Fatal(err)
		}
	}
	publish("verified")
	replaced := false
	cfg.OnStage = func(stage string) {
		if stage == "extract" {
			publish("refreshed")
			replaced = true
		}
	}
	if err := InstallBinaryPackage(t.Context(), "=app-misc/demo-1", cfg); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "payload"))
	if !replaced || err != nil || string(got) != "verified" {
		t.Fatalf("replaced=%t installed=%q err=%v", replaced, got, err)
	}
}

func TestPMSBinaryRequiredUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, required := range []string{"ssl", "ssl? ( missing )", "^^ ( ssl", "^^ ( ( ssl? ( implicit ) ) implicit )", "^^ ( ssl? ( implicit ) implicit )", "!ssl implicit"} {
				base := t.TempDir()
				image, root := filepath.Join(base, "image"), filepath.Join(base, "root")
				for _, dir := range []string{image, root} {
					if err := os.Mkdir(dir, 0755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(image, "payload"), []byte("payload"), 0644); err != nil {
					t.Fatal(err)
				}
				meta := map[string][]byte{
					"CATEGORY": []byte("app-misc"), "PF": []byte("probe-1"), "SLOT": []byte("0"), "EAPI": []byte(api),
					"IUSE": []byte("+ssl"), "IUSE_EFFECTIVE": []byte("ssl implicit"), "USE": []byte("implicit"), "REQUIRED_USE": []byte(required),
				}
				cfg := &RebuildConfig{BinaryPackagePath: filepath.Join(base, "probe.gpkg.tar"), RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), WorkDirBase: filepath.Join(base, "work"), JournalDir: filepath.Join(base, "journal")}
				if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: cfg.BinaryPackagePath, Basename: "probe-1", ImageRoot: image, Metadata: meta}); err != nil {
					t.Fatal(err)
				}
				for _, step := range []func(context.Context, string, *RebuildConfig) error{PreflightBinaryPackageContext, InstallBinaryPackage} {
					err := step(t.Context(), "app-misc/probe-1", cfg)
					if required == "!ssl implicit" || required == "^^ ( ssl? ( implicit ) implicit )" {
						if err != nil {
							t.Fatal(err)
						}
						continue
					}
					if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
						t.Errorf("%s: expected rejection, got %v", required, err)
					}
					if _, err := os.Stat(filepath.Join(root, "payload")); !os.IsNotExist(err) {
						t.Errorf("%s: payload present or inaccessible: %v", required, err)
					}
				}
			}
		})
	}
}

func TestPublishBuiltGPKGCompanionIndexes(t *testing.T) {
	for _, mode := range []string{"matching", "compressed-only", "stale", "signed"} {
		t.Run(mode, func(t *testing.T) {
			cfg := &RebuildConfig{PackageDir: t.TempDir()}
			image := t.TempDir()
			if err := os.WriteFile(filepath.Join(image, "demo"), []byte("test"), 0644); err != nil {
				t.Fatal(err)
			}
			publish := func() (string, error) {
				return publishBuiltGPKG(t.Context(), cfg, nil, "app-misc", "demo-1", image, map[string]string{"CATEGORY": "app-misc", "PF": "demo-1", "SLOT": "0", "EAPI": "8"}, nil)
			}
			if _, err := publish(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(cfg.PackageDir, "Packages")
			plain, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for suffix, codec := range map[string]string{".gz": "gzip", ".zst": "zstd"} {
				raw := plain
				if mode == "stale" && suffix == ".gz" {
					raw = []byte("PACKAGES: 0\n\n")
				}
				data, err := binpkg.EncodeIndex(t.Context(), codec, raw)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path+suffix, data, 0640); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "compressed-only" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "signed" {
				if err := os.WriteFile(path+".sig", []byte("signature"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			_, err = publish()
			if mode == "signed" || mode == "stale" {
				if err == nil {
					t.Fatal("published with unsafe index")
				}
				if _, err := os.Stat(filepath.Join(cfg.PackageDir, "app-misc/demo/demo-1-2.gpkg.tar")); !os.IsNotExist(err) {
					t.Fatalf("unexpected artifact: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			index, err := binpkg.ReadPackagesIndex(path)
			if err != nil || len(index.Packages) != 2 || index.Packages[1]["BUILD_ID"] != "2" {
				t.Fatalf("index=%+v err=%v", index, err)
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, suffix := range []string{".gz", ".zst"} {
				data, err := os.ReadFile(path + suffix)
				if err != nil {
					t.Fatal(err)
				}
				got, _, err := binpkg.DecodeIndex(t.Context(), "Packages"+suffix, data)
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s stale: %v", suffix, err)
				}
			}
		})
	}
}
