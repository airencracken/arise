package resolve

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResumeOptionsRoundTripAndInvalidWriteIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resume")
	options := &ResumeOptions{
		RecoverySetID: "00112233445566778899aabbccddeeff", Version: 1, Root: "/alternate", VDB: "/alternate/var/db/pkg",
		ConfigRoot: "/alternate/etc/portage", BinpkgDir: "/alternate/binpkgs",
		WorldFile:    "/alternate/world",
		BuildPkgOnly: true, UsePkgOnly: true, RequireSignature: true, Jobs: 3,
		SpaceReserve: 18, LoadAverage: 2,
		CompilerJobs: 4, SmartJobs: true, JobsMemoryMiB: 5120, JobsCPUs: 6,
	}
	if err := SaveResumeWithOptions(path, &ResolveResult{}, []string{"app-editors/vim"}, options); err != nil {
		t.Fatal(err)
	}
	remaining, selected, digest, got, err := LoadResumeOptionsSnapshot(path)
	if err != nil || len(remaining) != 0 || len(selected) != 1 || got == nil || *got != *options || len(digest) != 64 {
		t.Fatal(remaining, selected, digest, got, err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ResumeOptions){
		func(o *ResumeOptions) { o.Root = "relative" },
		func(o *ResumeOptions) { o.Version++ },
		func(o *ResumeOptions) { o.RecoverySetID = "../sets/unrelated" },
		func(o *ResumeOptions) { o.Jobs = -1 },
		func(o *ResumeOptions) { o.JobsMemoryMiB = -1 },
		func(o *ResumeOptions) { o.JobsCPUs = 1 << 40 },
		func(o *ResumeOptions) { o.CompilerJobs = -1 },
		func(o *ResumeOptions) { o.SmartJobs = false },
		func(o *ResumeOptions) { o.TrustedKeyring = "/keys\ninvalid" },
	} {
		invalid := *options
		mutate(&invalid)
		if err := SaveResumeWithOptions(path, &ResolveResult{}, nil, &invalid); err == nil {
			t.Fatal("invalid options were accepted", invalid)
		}
	}
	if bytes, err := os.ReadFile(path); err != nil || string(bytes) != string(original) {
		t.Fatal("invalid options replaced the valid checkpoint", err)
	}
	options.Jobs++
	if err := SaveResumeWithOptions(path, &ResolveResult{}, []string{"app-editors/vim"}, options); err != nil {
		t.Fatal(err)
	}
	_, _, next, _, err := LoadResumeOptionsSnapshot(path)
	if err != nil || next == digest {
		t.Fatal("options were omitted from the checkpoint digest", err)
	}
	if err := SaveResume(path, &ResolveResult{}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, legacy, err := LoadResumeOptionsSnapshot(path); err != nil || legacy != nil {
		t.Fatal("legacy checkpoint failed", legacy, err)
	}
}
