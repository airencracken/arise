package main

import (
	"strings"
	"testing"
)

func TestBootstrapRefusesForeignRootAndRespectsPretend(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	t.Cleanup(setMoveInstGlobals(t, root, db, repo, config))
	args := []string{"--create"}
	if err := rescueBootstrap(t.Context(), args); err == nil || !strings.Contains(err.Error(), "prepared chroot") {
		t.Fatalf("foreign create: %v", err)
	}
	*pretend = true
	if err := rescueBootstrap(t.Context(), args); err == nil || !strings.Contains(err.Error(), "no matching Python") {
		t.Fatalf("pretend did not inspect the target: %v", err)
	}
	if _, _, err := commandEffort(t.Context(), "rescue", []string{"bootstrap", "--effort", "deep"}); err == nil {
		t.Fatal("accepted unsupported effort")
	}
}
