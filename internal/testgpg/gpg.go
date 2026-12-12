// Package testgpg provides isolated signing keys for binary package tests.
package testgpg

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"testing"
)

// New returns a GPG command runner with a private keyring and agent.
func New(t *testing.T) func([]byte, ...string) []byte {
	t.Helper()
	for _, tool := range []string{"gpg", "gpgv", "gpgconf"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " unavailable")
		}
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	// Portage's deeply nested TMPDIR can exceed the Linux Unix socket
	// limit. Keep the keyring in the test directory and give the agent
	// a short name for it until the agent has been stopped.
	if runtime.GOOS == "linux" && len(home+"/S.gpg-agent.browser") >= 108 {
		dir, err := os.Open(home)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { dir.Close() })
		home = fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), dir.Fd())
	}
	t.Cleanup(func() {
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "gpg-agent").Run()
	})
	return func(input []byte, args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "gpg", append([]string{"--homedir", home, "--batch", "--no-options", "--pinentry-mode", "loopback", "--passphrase", ""}, args...)...)
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("gpg: %s %v", stderr.String(), err)
		}
		return out
	}
}
