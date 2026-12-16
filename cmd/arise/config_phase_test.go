package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dsnet/compress/bzip2"
)

// Model a Prefix installation of Arise as well as a Prefix target.
// Otherwise the host VDB participates in phase locking during the test.
func TestPrefixConfigProcess(t *testing.T) {
	if os.Getenv("ARISE_TEST_PREFIX_PROCESS") != "1" {
		return
	}
	builtInPrefix = os.Getenv("EPREFIX")
	TestPrefixProcess(t)
}

func TestPMSConfigPrompt(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			prefix := t.TempDir()
			db := filepath.Join(prefix, "var/db/pkg/app-misc/example-2")
			for _, dir := range []string{db, filepath.Join(prefix, "etc/portage")} {
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			var env bytes.Buffer
			w, err := bzip2.NewWriter(&env, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, "EAPI="+eapi+"\n"+`pkg_config ()
{
	einfo "configuration"
	einfon "Choice? "
	IFS= read -r answer || die "no reply"
	[[ $answer == 'a b' ]] || die "wrong reply"
	printf 'accepted\n'
}
`); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{"SLOT": "0", "repository": "gentoo", "EAPI": eapi, "EPREFIX": prefix, "CONTENTS": "", "DEFINED_PHASES": "config", "example-2.ebuild": "EAPI=" + eapi + "\nSLOT=0\npkg_config() { die 'ran ebuild'; }\n", "environment.bz2": env.String()} {
				if err := os.WriteFile(filepath.Join(db, name), []byte(value), 0644); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPrefixConfigProcess$", "--", "config", "app-misc/example")
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + prefix, "ROOT=/", "EPREFIX=" + prefix, "ARISE_TEST_PREFIX_PROCESS=1", "NO_COLOR=1"}
			var stdout bytes.Buffer
			cmd.Stdout = &stdout
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(output)
			prompt, readErr := reader.ReadString('?')
			if readErr == nil {
				if _, err := io.WriteString(input, "a b\n"); err != nil {
					t.Error(err)
				}
			}
			input.Close()
			rest, err := io.ReadAll(reader)
			if err != nil {
				t.Error(err)
			}
			if err := cmd.Wait(); err != nil || readErr != nil || !strings.Contains(prompt, "configuration\nChoice?") || strings.Contains(prompt, "ARISE_ELOG") || !strings.Contains(stdout.String(), "accepted\n") {
				t.Fatalf("interactive config: %v, read %v, stdout %q stderr %q", err, readErr, stdout.String(), prompt+string(rest))
			}
		})
	}
}
