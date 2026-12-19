package binpkg

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestAdvertisedBinaryMetadataPreservesSubslot(t *testing.T) {
	base := t.TempDir()
	image := filepath.Join(base, "image")
	if err := os.Mkdir(image, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "demo-1.gpkg.tar")
	meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-1"), "SLOT": []byte("0/abi2"), "EAPI": []byte("8")}
	if err := CreateGPKG(context.Background(), GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: image, Metadata: meta}); err != nil {
		t.Fatal(err)
	}
	info, err := ReadInfo(path)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := NewPackageIndexEntry(path, base, info, meta)
	if err != nil {
		t.Fatal(err)
	}
	if entry["SLOT"] != "0/abi2" {
		t.Errorf("advertised SLOT = %q", entry["SLOT"])
	}
	advertised, err := PackageInfoFromIndex(entry, filepath.Join(base, "cache"))
	if err != nil {
		t.Fatal(err)
	}
	if advertised.Slot != info.Slot || advertised.Subslot != info.Subslot {
		t.Errorf("advertised ABI differs: %+v vs %+v", advertised, info)
	}
}

func TestCompatibleCandidatesSelectNewestUsableBuild(t *testing.T) {
	older := &BinPkgInfo{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", BuildID: "2", Use: "feature", Path: "older"}
	newer := &BinPkgInfo{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", BuildID: "10", Use: "feature", Path: "newer"}
	incompatible := &BinPkgInfo{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", BuildID: "20", Path: "wrong-use"}
	policy := CompatibilityPolicy{RespectUse: true, IUse: "feature", UseFlags: map[string]bool{"feature": true}}
	for _, candidates := range [][]*BinPkgInfo{{older, newer, incompatible}, {incompatible, newer, older}} {
		got, err := FindCompatibleCandidate(candidates, "=app-misc/demo-1", policy)
		if err != nil || got != newer {
			t.Fatalf("newest compatible instance = %+v, %v", got, err)
		}
	}
}

func TestAdvertisedBinaryRejectsUnusableAcquisitionMetadata(t *testing.T) {
	valid := PackageIndexEntry{"CPV": "app-misc/demo-1", "PATH": "app-misc/demo/demo-1.gpkg.tar", "SIZE": "12", "SHA512": strings.Repeat("a", 128), "SLOT": "0", "EAPI": "8"}
	oversized := cloneStringMap(valid)
	oversized["SIZE"] = strconv.FormatInt(maxGPKGContainerMember+1, 10)
	if _, err := PackageInfoFromIndex(oversized, t.TempDir()); err == nil {
		t.Fatal("accepted an archive too large to acquire")
	}
	for key, value := range map[string]string{"CPV": "invalid", "PATH": "../escape", "SIZE": "0", "SHA512": "", "SLOT": "", "EAPI": ""} {
		t.Run(key, func(t *testing.T) {
			entry := cloneStringMap(valid)
			entry[key] = value
			if _, err := PackageInfoFromIndex(entry, t.TempDir()); err == nil {
				t.Fatal("unusable remote entry accepted")
			}
		})
	}
}

func TestAcquireRejectsIndexDriftBeforeReplacingCache(t *testing.T) {
	host, cache := t.TempDir(), t.TempDir()
	path := filepath.Join(host, "demo-1.gpkg.tar")
	meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("demo-1"), "SLOT": []byte("0/2"), "EAPI": []byte("8"), "USE": []byte("foo bar"), "BUILD_ID": []byte("42"), "repository": []byte("gentoo")}
	if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: path, Basename: "demo-1", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
		t.Fatal(err)
	}
	info, err := ReadInfo(path)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := NewPackageIndexEntry(path, host, info, meta)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(host)))
	defer server.Close()
	prior := filepath.Join(cache, valid["PATH"])
	for key, bad := range map[string]string{"CPV": "app-misc/other-1", "SLOT": "0/3", "EAPI": "7", "USE": "bar", "BUILD_ID": "41", "repository": "other", "SHA512": strings.Repeat("1", 128), "SIZE": "3", "DEFINED_PHASES": "postinst", "IUSE": "foo baz", "RDEPEND": "dev-libs/changed", "PDEPEND": "dev-libs/after", "IDEPEND": "dev-libs/installer"} {
		t.Run(key, func(t *testing.T) {
			if err := os.WriteFile(prior, []byte("previous"), 0644); err != nil {
				t.Fatal(err)
			}
			entry := cloneStringMap(valid)
			entry[key] = bad
			if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, entry, SignaturePolicy(false, "")); err == nil {
				t.Errorf("accepted inconsistent %s", key)
			}
			if data, err := os.ReadFile(prior); err != nil || string(data) != "previous" {
				t.Error("lost previous cache entry")
			}
			if files, err := os.ReadDir(cache); err != nil || len(files) != 1 {
				t.Fatalf("staging leftovers: %v %v", files, err)
			}
		})
	}
	if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, valid, SignaturePolicy(true, "")); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Errorf("accepted unsigned archive: %v", err)
	}
	if data, err := os.ReadFile(prior); err != nil || string(data) != "previous" {
		t.Error("unsigned archive replaced cache")
	}
	valid["USE"] = "bar foo"
	if _, err := AcquireIndexedPackage(t.Context(), server.URL, cache, valid, SignaturePolicy(false, "")); err != nil {
		t.Fatal(err)
	}
}

func TestBinarySelectionRespectsAtomAndDefaultSubslot(t *testing.T) {
	makePkg := func(v, slot, repo string) *BinPkgInfo {
		return &BinPkgInfo{EAPI: "8", Category: "app-misc", Package: "demo", Version: v, Slot: slot, Repository: repo}
	}
	revision := makePkg("1.2.3-r1", "0", "gentoo")
	patch := makePkg("1.2.4", "1", "overlay")
	other := makePkg("10", "2", "overlay")
	for _, tc := range []struct {
		request string
		policy  CompatibilityPolicy
		want    *BinPkgInfo
	}{
		{"~app-misc/demo-1.2.3", CompatibilityPolicy{}, revision},
		{"~app-misc/demo-1.2.3-r2", CompatibilityPolicy{}, revision},
		{"~app-misc/demo-1.2", CompatibilityPolicy{}, nil},
		{"=app-misc/demo-1*", CompatibilityPolicy{}, patch},
		{"app-misc/demo:0/0", CompatibilityPolicy{}, revision},
		{"app-misc/demo:1::gentoo", CompatibilityPolicy{}, nil},
		{"app-misc/demo::gentoo", CompatibilityPolicy{}, revision},
		{"app-misc/demo", CompatibilityPolicy{Slot: "0", Subslot: "1"}, nil},
	} {
		got, err := FindCompatibleCandidate([]*BinPkgInfo{other, patch, revision}, tc.request, tc.policy)
		if err != nil || got != tc.want {
			t.Errorf("%s policy=%+v got=%+v want=%+v err=%v", tc.request, tc.policy, got, tc.want, err)
		}
	}
}
func TestSelectionDigestAndLifecycle(t *testing.T) {
	original := BinPkgInfo{IUse: "+ssl test", Use: "test ssl", RuntimeDeps: RuntimeDependencies{RDepend: "|| ( cat/a cat/b )"}}
	other := original
	other.IUse = "test   +ssl"
	other.Use = "ssl test"
	other.RuntimeDeps.RDepend = "||  ( cat/a\ncat/b )"
	if original.SelectionSHA256() != other.SelectionSHA256() {
		t.Fatal("harmless whitespace or flag ordering changed the plan")
	}
	other.RuntimeDeps.RDepend = "|| ( cat/b cat/a )"
	if original.SelectionSHA256() == other.SelectionSHA256() {
		t.Fatal("provider order change lost")
	}
	for _, phase := range []string{"pretend", "setup", "preinst", "postinst", "prerm", "postrm"} {
		for _, prefix := range []string{"", "pkg_"} {
			other = original
			other.DefinedPhases = "compile " + prefix + phase + " install"
			if BinaryLifecycleError(other.DefinedPhases) == nil || original.SelectionSHA256() == other.SelectionSHA256() {
				t.Errorf("ignored %s", other.DefinedPhases)
			}
		}
	}
}

func TestPrefixIndexAndSelection(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "probe-1.gpkg.tar")
	meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte("probe-1"), "SLOT": []byte("0"), "EAPI": []byte("8"), "EPREFIX": []byte("/opt/gentoo\n")}
	if err := CreateGPKG(t.Context(), GPKGCreateRequest{Path: archive, Basename: "probe-1", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
		t.Fatal(err)
	}
	info, err := ReadInfo(archive)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := NewPackageIndexEntry(archive, base, info, meta)
	if err != nil {
		t.Fatal(err)
	}
	ad, err := PackageInfoFromIndex(entry, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if info.EPrefix != "/opt/gentoo" || ad.EPrefix != info.EPrefix {
		t.Fatalf("prefix lost in index: %q, %q", info.EPrefix, ad.EPrefix)
	}
	if err := validateIndexedArchive(info, entry); err != nil {
		t.Fatal(err)
	}
	delete(entry, "EPREFIX")
	if err := validateIndexedArchive(info, entry); err == nil {
		t.Fatal("unadvertised prefix accepted")
	}
	native := *info
	native.EPrefix = ""
	native.Path = "native"
	other := *info
	other.EPrefix = "/opt/other"
	if native.SelectionSHA256() == info.SelectionSHA256() || other.SelectionSHA256() == info.SelectionSHA256() {
		t.Fatal("plan omits EPREFIX")
	}
	for _, prefix := range []string{"/opt/gentoo", "/opt/gentoo/"} {
		selected, err := FindCompatibleCandidate([]*BinPkgInfo{&native, info}, "=app-misc/probe-1", CompatibilityPolicy{EPrefix: prefix})
		if err != nil || selected != info {
			t.Fatalf("prefix %q selected %+v: %v", prefix, selected, err)
		}
	}
	for _, bad := range []string{"/opt/gentoo2", "/opt/gentoo/../gentoo", "opt/gentoo"} {
		selected, _ := FindCompatibleCandidate([]*BinPkgInfo{&native, info}, "=app-misc/probe-1", CompatibilityPolicy{EPrefix: bad})
		if selected != nil {
			t.Fatalf("selected %s with wrong target %q", selected.Path, bad)
		}
	}
	got, err := FindCompatibleCandidate([]*BinPkgInfo{ad, info, &native}, "=app-misc/probe-1", CompatibilityPolicy{})
	if err != nil || got != &native {
		t.Fatalf("selected %+v for native install: %v", got, err)
	}
}
