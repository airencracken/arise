package pythoncleaner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferredPolicyTargetUsesSingleThenOrderedTarget(t *testing.T) {
	target, err := PreferredPolicyTarget(Policy{
		Targets: []string{"python3_14", "python3_13"}, SingleTarget: "python3_13",
	})
	if err != nil || target != "python3_13" {
		t.Fatalf("target = %q, %v", target, err)
	}
	target, err = PreferredPolicyTarget(Policy{Targets: []string{"python3_14"}})
	if err != nil || target != "python3_14" {
		t.Fatalf("target = %q, %v", target, err)
	}
	if _, err := PreferredPolicyTarget(Policy{}); err == nil {
		t.Fatal("empty policy accepted")
	}
}

func TestPublishPreferenceIsAtomicPreservesFallbacksAndRemovesContradiction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "python-exec.conf")
	input := "# local preference\npython3.13\n-python3.14\n\npython3.12\npython3.14\n"
	if err := os.WriteFile(path, []byte(input), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := PublishPreference(path, "python3_14"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "python3.14\n# local preference\npython3.13\n\npython3.12\n"
	if string(data) != want {
		t.Fatalf("preference = %q, want %q", data, want)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v", info.Mode().Perm(), err)
	}
	preference, err := ParsePreference(path)
	if err != nil || len(preference) == 0 || preference[0] != "python3_14" {
		t.Fatalf("published preference = %v, %v", preference, err)
	}
}

func TestPublishPreferenceRejectsSymlinkAndInvalidTarget(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	link := filepath.Join(root, "link")
	if err := os.WriteFile(real, []byte("python3.13\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := PublishPreference(link, "python3_14"); err == nil {
		t.Fatal("symlink preference accepted")
	}
	if err := PublishPreference(real, "../../escape"); err == nil {
		t.Fatal("invalid preference target accepted")
	}
}

func TestPublishPreferenceRenameFailurePreservesPreviousFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "python-exec.conf")
	if err := os.WriteFile(path, []byte("python3.13\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	original := renamePreference
	t.Cleanup(func() { renamePreference = original })
	renamePreference = func(string, string) error { return errors.New("injected rename failure") }
	if err := PublishPreference(path, "python3_14"); err == nil {
		t.Fatal("rename failure ignored")
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(data)) != "python3.13" {
		t.Fatalf("previous preference changed: %q %v", data, err)
	}
}

type incompleteFile struct {
	*os.File
	modeFailure bool
	short       bool
}

func (f incompleteFile) Chmod(mode os.FileMode) error {
	if f.modeFailure {
		return os.ErrPermission
	}
	return f.File.Chmod(mode)
}

func (f incompleteFile) Write(data []byte) (int, error) {
	n, err := f.File.Write(data[:1])
	if err == nil && !f.short {
		err = errors.New("disk full")
	}
	return n, err
}

func TestIncompleteWritesPreservePreferenceAndCheckpoint(t *testing.T) {
	origPref, origResume := createPreferenceTemp, createPythonResumeTemp
	t.Cleanup(func() { createPreferenceTemp, createPythonResumeTemp = origPref, origResume })
	for _, failure := range []string{"chmod", "write", "short"} {
		fail := func(dir, pattern string) (incompleteFile, error) {
			file, err := os.CreateTemp(dir, pattern)
			return incompleteFile{file, failure == "chmod", failure == "short"}, err
		}
		createPreferenceTemp = func(dir, pattern string) (preferenceFile, error) { return fail(dir, pattern) }
		createPythonResumeTemp = func(dir, pattern string) (pythonResumeFile, error) { return fail(dir, pattern) }
		for _, op := range []string{"preference", "checkpoint"} {
			t.Run(op+"/"+failure, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "previous")
				if err := os.WriteFile(path, []byte("python3.12\n"), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				if op == "preference" {
					err = PublishPreference(path, "python3_14")
				} else {
					err = writePythonResumeAtomic(path, []byte("replacement"))
				}
				if err == nil {
					t.Error("published incomplete write")
				}
				if data, e := os.ReadFile(path); e != nil || string(data) != "python3.12\n" {
					t.Errorf("previous file changed to %q: %v", data, e)
				}
				if files, e := os.ReadDir(dir); e != nil || len(files) != 1 {
					t.Errorf("temporary files: %v %v", files, e)
				}
			})
		}
	}
}
