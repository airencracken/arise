package recoveryset

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPublishedSetStartsActiveAndStatusTransitionsAtomically(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	path, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	status, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != StatusActive || status.SetID != request.SetID {
		t.Fatalf("initial status = %+v", status)
	}
	if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
		t.Fatal(err)
	}
	status, err = ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != StatusPendingVerification {
		t.Fatalf("updated status = %+v", status)
	}
	temporaries, err := filepath.Glob(filepath.Join(path, ".status.json.tmp-*"))
	if err != nil || len(temporaries) != 0 {
		t.Fatalf("status update retained temporaries %v: %v", temporaries, err)
	}
}

func TestStatusSchemaRejectsContradictoryFailureReasons(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	path, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkStatus(path, StatusFailed, ""); err == nil {
		t.Fatal("MarkStatus() accepted failed status without a reason")
	}
	if err := MarkStatus(path, StatusVerified, "failure"); err == nil {
		t.Fatal("MarkStatus() accepted failure reason for verified status")
	}
	if err := MarkStatus(path, StatusName("unknown"), ""); err == nil {
		t.Fatal("MarkStatus() accepted an unknown state")
	}
}

func TestPruneVerifiedPreservesEveryNonCollectibleState(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	statuses := map[string]StatusName{
		"active": StatusActive, "pending": StatusPendingVerification,
		"failed": StatusFailed, "rollback": StatusPendingRollback,
		"verified-old": StatusVerified, "verified-new": StatusVerified,
	}
	for id, state := range statuses {
		request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
		request.SetID, request.OperationID = id, "operation-"+id
		path, err := Publish(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		reason := ""
		if state == StatusFailed {
			reason = "injected operation failure"
		}
		if state == StatusVerified {
			if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
				t.Fatal(err)
			}
			current, err := ReadStatus(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := CheckAfterReboot(path, current.CaptureBootID+"-next"); err != nil {
				t.Fatal(err)
			}
			if err := VerifyAfterReboot(path, current.CaptureBootID+"-next"); err != nil {
				t.Fatal(err)
			}
		} else if err := MarkStatus(path, state, reason); err != nil {
			t.Fatal(err)
		}
	}
	result, err := PruneVerified(filepath.Join(base, "recovery"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 1 || !strings.HasPrefix(result.Removed[0], "verified-") {
		t.Fatalf("prune removed = %v", result.Removed)
	}
	for _, protected := range []string{"active", "pending", "failed", "rollback"} {
		if _, err := os.Stat(filepath.Join(base, "recovery", "sets", protected)); err != nil {
			t.Fatalf("protected set %s was removed: %v", protected, err)
		}
	}
	verifiedRemaining := 0
	for _, id := range []string{"verified-old", "verified-new"} {
		if _, err := os.Stat(filepath.Join(base, "recovery", "sets", id)); err == nil {
			verifiedRemaining++
		}
	}
	if verifiedRemaining != 1 {
		t.Fatalf("verified sets remaining = %d, want 1", verifiedRemaining)
	}
}

func TestPrunePreservesSetsWithMissingOrMalformedStatus(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	path, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "status.json"), []byte("{malformed"), 0644); err != nil {
		t.Fatal(err)
	}
	result, err := PruneVerified(request.Directory, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 0 {
		t.Fatalf("pruned malformed-status set: %v", result.Removed)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("malformed-status set was not preserved: %v", err)
	}
}

func TestPruneRejectsNegativeRetention(t *testing.T) {
	if _, err := PruneVerified(t.TempDir(), -1); err == nil {
		t.Fatal("PruneVerified() accepted negative retention")
	}
}

func TestPruneCollectsOnlyObjectsUnreferencedByEveryRemainingSet(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	firstPath, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.SetID, request.OperationID = "set-2", "operation-2"
	secondPath, err := Publish(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	markVerifiedForTest(t, firstPath)
	if err := MarkStatus(secondPath, StatusActive, ""); err != nil {
		t.Fatal(err)
	}
	result, err := PruneVerified(request.Directory, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 1 || len(result.RemovedObjects) != 0 {
		t.Fatalf("first prune = %+v", result)
	}
	markVerifiedForTest(t, secondPath)
	preview, err := PreviewPruneVerified(request.Directory, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(secondPath); err != nil {
		t.Fatal(err)
	}
	result, err = PruneVerified(request.Directory, 0)
	if !reflect.DeepEqual(preview, result) {
		t.Fatalf("preview=%+v applied=%+v", preview, result)
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Removed) != 1 || len(result.RemovedObjects) != 1 {
		t.Fatalf("second prune = %+v", result)
	}
	if _, err := os.Stat(filepath.Join(request.Directory, "objects", "sha256", result.RemovedObjects[0])); !os.IsNotExist(err) {
		t.Fatalf("unreferenced object remains: %v", err)
	}
}

func markVerifiedForTest(t *testing.T, path string) {
	t.Helper()
	if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
		t.Fatal(err)
	}
	status, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyAfterReboot(path, status.CaptureBootID+"-next"); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyAfterRebootRequiresPendingStateAndDifferentBoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	path, err := Publish(context.Background(), validRequest(base, root, []Package{{VDBEntryPath: vdb}}))
	if err != nil {
		t.Fatal(err)
	}
	status, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyAfterReboot(path, status.CaptureBootID+"-next"); err == nil {
		t.Fatal("VerifyAfterReboot() accepted an active set")
	}
	if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAfterReboot(path, status.CaptureBootID); err == nil {
		t.Fatal("VerifyAfterReboot() accepted the capture boot")
	}
	if err := VerifyAfterReboot(path, status.CaptureBootID+"-next"); err != nil {
		t.Fatal(err)
	}
	verified, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Status != StatusVerified || verified.VerifiedBootID == verified.CaptureBootID {
		t.Fatalf("verified status = %+v", verified)
	}
	if err := MarkStatus(path, StatusVerified, ""); err == nil {
		t.Fatal("MarkStatus() bypassed reboot verification")
	}
}

func TestRestoringAnOlderSetRequiresAnotherBoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	entry := createInstalledFixture(t, base, root, "app-misc", "demo", "1", "usr/bin/demo")
	path, err := Publish(t.Context(), validRequest(base, root, []Package{{VDBEntryPath: entry}}))
	if err != nil {
		t.Fatal(err)
	}
	status, err := ReadStatus(path)
	if err != nil {
		t.Fatal(err)
	}
	current := status.CaptureBootID
	status.CaptureBootID = "earlier-boot"
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "status.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
		t.Fatal(err)
	}
	if err := CheckAfterReboot(path, current); err == nil {
		t.Error("preview allowed same-boot verification")
	}
	if err := VerifyAfterReboot(path, current); err == nil {
		t.Fatal("verified on restore boot")
	}
	if err := VerifyAfterReboot(path, "subsequent-boot"); err != nil {
		t.Fatal(err)
	}
}
func TestPruneResumesAfterInterruptedRemoval(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "app-misc", "demo", "1", "usr/bin/demo")
	req := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	old, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	markVerifiedForTest(t, old)
	req.SetID = "set-2"
	req.OperationID = "op-2"
	live, err := Publish(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	tomb, err := retireVerifiedSet(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tomb, "status.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewPruneVerified(req.Directory, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tomb); err != nil {
		t.Fatalf("preview collected tombstone: %v", err)
	}
	for i := 0; i < 2; i++ {
		result, err := PruneVerified(req.Directory, 0)
		if err != nil || len(result.RemovedObjects) != 0 {
			t.Fatalf("shared object lost: %v %v", result, err)
		}
		if _, err := os.Stat(tomb); !os.IsNotExist(err) {
			t.Fatalf("partial set left behind: %v", err)
		}
		if _, err := Read(live); err != nil {
			t.Fatal(err)
		}
	}
	req.SetID = ".pruned-" + strings.Repeat("a", 32)
	if _, err := Publish(t.Context(), req); err == nil {
		t.Fatal("accepted reserved ID")
	}
}

func TestPinnedSetSurvivesVerificationAndPruning(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	vdb := createInstalledFixture(t, base, root, "sys-devel", "first", "1", "usr/bin/first")
	request := validRequest(base, root, []Package{{VDBEntryPath: vdb}})
	dir := request.Directory
	for _, id := range []string{"important", "recent"} {
		request.SetID = id
		path, err := Publish(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		if id == "important" {
			if err := SetPinned(dir, id, true, true); err != nil {
				t.Fatal(err)
			}
			if st, err := ReadStatus(path); err != nil || st.Pinned {
				t.Fatalf("preview changed status %v: %v", st, err)
			}
			if err := SetPinned(dir, id, true, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := MarkStatus(path, StatusPendingVerification, ""); err != nil {
			t.Fatal(err)
		}
		if err := VerifyAfterReboot(path, "test-next-boot"); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"", "..", "../important", "a/b", ".hidden"} {
		if SetPinned(dir, bad, true, false) == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	r, err := PreviewPruneVerified(dir, 1)
	if err != nil || len(r.Removed) != 0 || len(r.Pinned) != 1 || r.Pinned[0] != "important" {
		t.Fatalf("preview %+v %v", r, err)
	}
	r, err = PruneVerified(dir, 0)
	if err != nil || len(r.Removed) != 1 || r.Removed[0] != "recent" || len(r.RemovedObjects) != 0 {
		t.Fatalf("prune %+v %v", r, err)
	}
	path := filepath.Join(dir, "sets", "important")
	before, err := ReadStatus(path)
	if err != nil || !before.Pinned {
		t.Fatalf("pin lost %v: %v", before, err)
	}
	if err := SetPinned(dir, "important", false, false); err != nil {
		t.Fatal(err)
	}
	after, err := ReadStatus(path)
	if err != nil || after.Pinned || !before.UpdatedAt.Equal(after.UpdatedAt) {
		t.Fatalf("unpin %v: %v", after, err)
	}
	r, err = PruneVerified(dir, 0)
	if err != nil || len(r.Removed) != 1 || len(r.RemovedObjects) != 1 {
		t.Fatalf("final prune %+v %v", r, err)
	}
}
