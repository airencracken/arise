package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/resolve"
)

func TestHashStatePathMatchesCanonicalEntryStream(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "value"), []byte("payload"), 0o640); err != nil {
		t.Fatal(err)
	}
	hash := sha256.New()
	if err := hashStatePath(hash, "fixture", root); err != nil {
		t.Fatal(err)
	}

	expected := sha256.New()
	for _, entry := range []struct {
		relative string
		path     string
	}{
		{".", root},
		{"nested", filepath.Join(root, "nested")},
		{filepath.Join("nested", "value"), filepath.Join(root, "nested", "value")},
	} {
		info, err := os.Lstat(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		expected.Write([]byte("fixture\x00" + filepath.ToSlash(entry.relative) + "\x00" +
			strconv.FormatUint(uint64(info.Mode()), 10) + "\x00"))
		if info.Mode().IsRegular() {
			expected.Write([]byte("payload"))
		}
	}
	if got, want := hex.EncodeToString(hash.Sum(nil)), hex.EncodeToString(expected.Sum(nil)); got != want {
		t.Fatalf("fingerprint = %s, want canonical stream %s", got, want)
	}
}

func TestHashStatePathPropagatesWriterFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 256*1024), 0o600); err != nil {
		t.Fatal(err)
	}
	err := hashStatePath(failingFingerprintWriter{remaining: 64}, "fixture", path)
	if err == nil || !strings.Contains(err.Error(), "injected fingerprint write failure") {
		t.Fatalf("writer failure = %v", err)
	}
}

type failingFingerprintWriter struct {
	remaining int
}

func (w failingFingerprintWriter) Write(data []byte) (int, error) {
	if len(data) <= w.remaining {
		return len(data), nil
	}
	return 0, fmt.Errorf("injected fingerprint write failure")
}

func TestCanonicalPlanSHA256IgnoresTimingAndMapOrder(t *testing.T) {
	first := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{{
		Atom: planTestAtom(t, "media-sound/apulse-0.1.14"), Action: "install", Slot: "0", Repository: "gentoo",
		UseFlags: map[string]bool{"test": false, "abi_x86_64": true},
	}}}
	second := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified, Install: []resolve.PkgAction{{
		Atom: planTestAtom(t, "media-sound/apulse-0.1.14"), Action: "install", Slot: "0", Repository: "gentoo",
		UseFlags: map[string]bool{"abi_x86_64": true, "test": false},
	}}, Metrics: resolve.ResolveMetrics{Search: 12345}}
	cfg := resolve.DefaultResolveConfig()
	left := canonicalPlanSHA256([]string{"media-sound/apulse"}, cfg, first, strings.Repeat("a", 64))
	right := canonicalPlanSHA256([]string{"media-sound/apulse"}, cfg, second, strings.Repeat("a", 64))
	if left != right {
		t.Fatalf("equivalent plans have different authorization digests: %s != %s", left, right)
	}
	changedOptions := cfg
	changedOptions.ExplicitReinstall = true
	if changed := canonicalPlanSHA256([]string{"media-sound/apulse"}, changedOptions, second, strings.Repeat("a", 64)); changed == left {
		t.Fatal("explicit reinstall semantics did not invalidate plan authorization")
	}
	second.Install[0].UseFlags["test"] = true
	if changed := canonicalPlanSHA256([]string{"media-sound/apulse"}, cfg, second, strings.Repeat("a", 64)); changed == left {
		t.Fatal("USE mutation did not invalidate plan authorization")
	}
}

func TestApprovalBindsBinaryMetadata(t *testing.T) {
	result := &resolve.ResolveResult{Install: []resolve.PkgAction{{
		Atom: planTestAtom(t, "app-misc/demo-1"), MergeType: "binary", BinaryPath: "/binpkgs/demo.gpkg.tar",
		BinaryMetadataSHA256: strings.Repeat("a", 64),
	}}}
	digest := func() string {
		return canonicalPlanSHA256([]string{"app-misc/demo"}, resolve.DefaultResolveConfig(), result, "")
	}
	before := digest()
	result.Install[0].BinaryMetadataSHA256 = strings.Repeat("b", 64)
	if digest() == before {
		t.Fatal("changed binary metadata still authorized")
	}
}

func TestPlanAuthorizationBindsResumeAndWorldSelections(t *testing.T) {
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
	cfg := resolve.DefaultResolveConfig()
	state := strings.Repeat("a", 64)
	original := canonicalPlanSHA256(nil, cfg, result, state)
	cfg.Resume = true
	if canonicalPlanSHA256(nil, cfg, result, state) == original {
		t.Fatal("resume semantics missing from authorization")
	}
	cfg.WorldSelections = []string{"cat/second", "cat/first"}
	selected := canonicalPlanSHA256(nil, cfg, result, state)
	if selected == original || optionsForPlan(cfg).WorldSelections[0] != "cat/first" || cfg.WorldSelections[0] != "cat/second" {
		t.Fatal("world selection binding is absent or mutates caller")
	}
	cfg.WorldSelections = []string{"cat/first", "cat/second"}
	if canonicalPlanSHA256(nil, cfg, result, state) != selected {
		t.Fatal("favorite set order changes authorization")
	}
	cfg.WorldSelections = []string{"cat/third"}
	if canonicalPlanSHA256(nil, cfg, result, state) == selected {
		t.Fatal("different world selections retain approval")
	}
}

func TestPlanAuthorizationBindsBlockerRemovalOrdering(t *testing.T) {
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified,
		Uninstall: []resolve.PkgAction{{Atom: planTestAtom(t, "perl-core/Test-Harness-3.500.0"), Action: "uninstall", RemovalBefore: []string{"virtual/perl-Test-Harness", "cat/other"}}},
	}
	cfg := resolve.DefaultResolveConfig()
	original := canonicalPlanSHA256(nil, cfg, result, "state")
	result.Uninstall[0].RemovalBefore = []string{"cat/other", "virtual/perl-Test-Harness"}
	if canonicalPlanSHA256(nil, cfg, result, "state") != original {
		t.Fatal("requester ordering changed the digest")
	}
	result.Uninstall[0].RemovalBefore = []string{"cat/other"}
	if canonicalPlanSHA256(nil, cfg, result, "state") == original {
		t.Fatal("removal requester mutation did not invalidate authorization")
	}
}

func TestMutationStateSHA256DetectsPolicyAndVDBChanges(t *testing.T) {
	base := t.TempDir()
	vdb := filepath.Join(base, "vdb")
	config := filepath.Join(base, "etc-portage")
	repo := filepath.Join(base, "repo")
	world := filepath.Join(base, "world")
	for _, directory := range []string{filepath.Join(vdb, "cat", "pkg-1"), config, filepath.Join(repo, "media-sound", "apulse"), filepath.Join(repo, "eclass")} {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(vdb, "cat", "pkg-1", "SLOT"):                           "0\n",
		filepath.Join(config, "make.conf"):                                   "USE=\"-test\"\n",
		filepath.Join(repo, "media-sound", "apulse", "apulse-0.1.14.ebuild"): "EAPI=8\n",
		filepath.Join(repo, "eclass", "cmake.eclass"):                        "EXPORT_FUNCTIONS src_configure\n",
		world: "app-shells/bash\n",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	action := resolve.PkgAction{Atom: planTestAtom(t, "media-sound/apulse-0.1.14"), Repository: "gentoo", RepositoryPath: repo}
	first, err := mutationStateSHA256(vdb, world, config, []resolve.PkgAction{action})
	if err != nil {
		t.Fatal(err)
	}
	full, err := captureMutationState(vdb, world, config, []resolve.PkgAction{action})
	if err != nil || full.sha256 != first || full.vdbEntries["cat/pkg-1/SLOT"] == "" || full.policy == "" {
		t.Fatalf("execution state differs from plan digest or lacks validation data: %+v, %v", full, err)
	}
	finish := startPreviewFingerprint(vdb)
	preview, err := finish(world, config, []resolve.PkgAction{action, action})
	if err != nil || preview != full.sha256 {
		t.Fatalf("preview disagrees with execution: %s, %v", preview, err)
	}
	// No final policy or selected inputs may be frozen before solving.
	finish = startPreviewFingerprint(vdb)
	if err := os.WriteFile(filepath.Join(config, "make.conf"), []byte("USE=\"test\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := mutationStateSHA256(vdb, world, config, []resolve.PkgAction{action})
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("policy mutation did not change state fingerprint")
	}
	if preview, err := finish(world, config, []resolve.PkgAction{action}); err != nil || preview != second {
		t.Fatalf("preview missed changed policy: %s, %v", preview, err)
	}
	loop := filepath.Join(base, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	if digest, err := startPreviewFingerprint(loop)(world, config, nil); err == nil || digest != "" {
		t.Fatalf("preview authorized unreadable VDB: %q, %v", digest, err)
	}
}

func TestValidatePlanAuthorizationRequiresExactDigest(t *testing.T) {
	digest := strings.Repeat("a", 64)
	if err := validatePlanAuthorization("", digest); err == nil {
		t.Fatal("missing digest accepted")
	}
	if err := validatePlanAuthorization(strings.Repeat("b", 64), digest); err == nil {
		t.Fatal("mismatched digest accepted")
	}
	if err := validatePlanAuthorization(digest, digest); err != nil {
		t.Fatal(err)
	}
}

func TestRequestedPlanAuthorizationRejectsStaleSavedPlanDuringPreflight(t *testing.T) {
	directory := t.TempDir()
	document := []byte(`{"complete":true,"operation":"install","plan_sha256":"` + strings.Repeat("a", 64) + `","resolution":{"verified":true,"verification":"verified"}}`)
	if _, err := savePlanDocument("stale", directory, document); err != nil {
		t.Fatal(err)
	}
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
	err := requestedPlanAuthorizationError("", "stale", directory, []string{"@world"}, resolve.DefaultResolveConfig(), result, strings.Repeat("b", 64))
	if err == nil || !strings.Contains(err.Error(), "does not match current verified plan") {
		t.Fatalf("stale preflight authorization error = %v", err)
	}
}

func TestRequestedPlanAuthorizationAcceptsMatchingReadOnlyAudit(t *testing.T) {
	directory := t.TempDir()
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
	cfg := resolve.DefaultResolveConfig()
	state := strings.Repeat("b", 64)
	digest := canonicalPlanSHA256([]string{"@world"}, cfg, result, state)
	document := []byte(`{"complete":true,"operation":"update","plan_sha256":"` + digest + `","resolution":{"verified":true,"verification":"verified"}}`)
	if _, err := savePlanDocument("matching", directory, document); err != nil {
		t.Fatal(err)
	}
	if err := requestedPlanAuthorizationError("", "matching", directory, []string{"@world"}, cfg, result, state); err != nil {
		t.Fatalf("matching read-only approval rejected: %v", err)
	}
}

func TestSavedPlanNameAndPathResolveToDigest(t *testing.T) {
	directory := t.TempDir()
	digest := strings.Repeat("a", 64)
	document := []byte(`{"complete":true,"resolution":{"verified":true,"verification":"verified"},"plan_sha256":"` + digest + `"}`)
	path, err := savePlanDocument("weekly-upgrade", directory, document)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(directory, "weekly-upgrade.json") {
		t.Fatalf("saved path=%s", path)
	}
	for _, reference := range []string{"weekly-upgrade", path} {
		got, err := approvedPlanDigest("", reference, directory)
		if err != nil || got != digest {
			t.Fatalf("approvedPlanDigest(%q)=%q, %v", reference, got, err)
		}
	}
	if _, err := approvedPlanDigest(digest, "weekly-upgrade", directory); err == nil {
		t.Fatal("simultaneous digest and saved-plan approval accepted")
	}
}

func TestSavePlanRefusesOverwriteAndPreservesExistingEvidence(t *testing.T) {
	directory := t.TempDir()
	first := []byte(`{"schema":1,"evidence":"first"}`)
	second := []byte(`{"schema":1,"evidence":"second"}`)
	path, err := savePlanDocument("evidence", directory, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := savePlanDocument("evidence", directory, second); err == nil {
		t.Fatal("existing saved plan was overwritten")
	}
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, first) {
		t.Fatalf("existing evidence changed to %q", actual)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "evidence.json" {
		t.Fatalf("staging residue = %v", entries)
	}
}

func TestSavedPlanNameContainingVersionDotGetsJSONSuffix(t *testing.T) {
	directory := t.TempDir()
	path, err := resolvePlanPath("libsoup-slot-2.4-upgrade", directory)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(directory, "libsoup-slot-2.4-upgrade.json")
	if path != want {
		t.Fatalf("resolved path=%q, want %q", path, want)
	}
}

func TestApprovedPlanRejectsIncompleteDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "incomplete.json")
	if err := os.WriteFile(path, []byte(`{"complete":false,"plan_sha256":"`+strings.Repeat("a", 64)+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := approvedPlanDigest("", path, t.TempDir()); err == nil {
		t.Fatal("incomplete saved plan accepted")
	}
}

func TestDescribeApprovedPlanDifferenceNamesOneshot(t *testing.T) {
	directory := t.TempDir()
	document := []byte(`{"complete":true,"operation":"install","plan_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","resolution":{"verified":true,"verification":"verified"},"options":{"backtrack":20}}`)
	if _, err := savePlanDocument("option-test", directory, document); err != nil {
		t.Fatal(err)
	}
	detail := describeApprovedPlanDifference("option-test", directory, resolve.ResolveConfig{Backtrack: 20, Oneshot: true})
	if !strings.Contains(detail, "oneshot (saved=false, current=true)") {
		t.Fatalf("difference = %q", detail)
	}
}

func TestParallelStateFingerprintMatchesSerial(t *testing.T) {
	root := t.TempDir()
	// Cross the prefetch threshold and wrap the batch window twice.
	for i := range 2650 {
		path := filepath.Join(root, fmt.Sprintf("%04d", i))
		size := i % 63
		if i%101 == 0 {
			size = 300 << 10
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte{byte(i)}, size), 0640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("missing", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	hash := func(workers int) (string, map[string]string) {
		t.Helper()
		old := runtime.GOMAXPROCS(workers)
		defer runtime.GOMAXPROCS(old)
		h := sha256.New()
		entries := make(map[string]string)
		if err := hashStatePathEntries(h, "vdb", root, entries); err != nil {
			t.Fatal(err)
		}
		locked := make(map[string]string)
		if err := hashStatePathEntries(io.Discard, "vdb", root, locked); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(locked, entries) {
			t.Fatalf("locked entry digests differ from approval with %d workers", workers)
		}
		return hex.EncodeToString(h.Sum(nil)), entries
	}
	want, records := hash(1)
	for _, workers := range []int{2, 6} {
		got, entries := hash(workers)
		if got != want || !maps.Equal(entries, records) {
			t.Fatalf("different stream or entry digests with %d workers", workers)
		}
	}
	path := filepath.Join(root, "0577")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, int(info.Size())), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got, entries := hash(4); got == want || entries["0577"] == records["0577"] {
		t.Fatal("same-size edit with restored timestamp escaped detection")
	}
	if err := hashStatePath(failingFingerprintWriter{}, "vdb", root); err == nil || !strings.Contains(err.Error(), "injected") {
		t.Fatalf("lost writer error: %v", err)
	}
	paths := make([]string, 650)
	for i := range paths {
		paths[i] = path
	}
	paths[501] = filepath.Join(root, "gone")
	if err := visitStatePaths(paths, func(string, stateEntry) error { return nil }); !os.IsNotExist(err) {
		t.Fatalf("lost read error: %v", err)
	}
	locked := make(map[string]string)
	if err := digestStatePaths(root, "vdb", paths, locked); !os.IsNotExist(err) || len(locked) != 0 {
		t.Fatalf("failed read published a partial locked snapshot: %d entries, %v", len(locked), err)
	}
}

func TestStateStreamRefusesReplacementAndSizeChange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "record")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	var stream stateStream
	read := func() error {
		return stream.write(sha256.New(), "vdb", "record", path, stateEntry{info: info})
	}
	if err := os.WriteFile(path, []byte("longer"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := read(); err == nil || !strings.Contains(err.Error(), "size changed") {
		t.Fatalf("accepted a changed file length: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("new", path); err != nil {
		t.Fatal(err)
	}
	if err := read(); err == nil {
		t.Fatal("followed a symlink substituted after lstat")
	}
}
