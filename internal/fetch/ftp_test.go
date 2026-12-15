package fetch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/distfiles"
)

// A local FTP server checks the control conversation as well as the
// bytes transferred over the separate data socket.
func serveFTP(listener net.Listener, mode string) error {
	control, err := listener.Accept()
	if err != nil {
		return err
	}
	defer control.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := control.SetDeadline(deadline); err != nil {
		return err
	}
	reader := bufio.NewReader(control)
	step := func(want, reply string) error {
		if want != "" {
			got, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			if got != want+"\r\n" {
				return fmt.Errorf("got %q, want %q", got, want)
			}
		}
		_, err := io.WriteString(control, reply+"\r\n")
		return err
	}
	for _, cmd := range [][2]string{
		{"", "220-welcome\r\n220 ready"}, {"USER anonymous", "331 password"}, {"PASS anonymous@", "230 OK"},
		{"TYPE I", "200 binary"}, {"CWD dir name", "250 cwd"},
	} {
		if err := step(cmd[0], cmd[1]); err != nil {
			return err
		}
	}
	data, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		return err
	}
	defer data.Close()
	if err := data.SetDeadline(deadline); err != nil {
		return err
	}
	port := data.Addr().(*net.TCPAddr).Port
	if mode == "pasv" {
		if err := step("EPSV", "502 not implemented"); err != nil {
			return err
		}
		// Use the existing control peer even if the PASV advertises another host.
		err = step("PASV", fmt.Sprintf("227 Passive (192,0,2,1,%d,%d)", port/256, port%256))
	} else {
		err = step("EPSV", fmt.Sprintf("229 Extended Passive (|||%d|)", port))
	}
	if err != nil {
		return err
	}
	conn, err := data.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := step("RETR original.tar", "150 opening"); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, "payload"); err != nil {
		return err
	}
	if err := conn.Close(); err != nil {
		return err
	}
	if mode == "abort" {
		return step("", "426 aborted")
	}
	return step("", "226 complete")
}

func TestPMSFTP(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, mode := range []string{"epsv", "pasv", "abort"} {
				t.Run(mode, func(t *testing.T) {
					ln, err := net.Listen("tcp4", "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					done := make(chan error, 1)
					go func() { done <- serveFTP(ln, mode) }()
					base := "ftp://" + ln.Addr().String()
					source := base + "/dir%20name/original.tar"
					cfg := FetchConfig{EAPI: eapi, DistfilesDir: t.TempDir(), Timeout: 4 * time.Second}
					if mode == "pasv" {
						cfg.MirrorGroups = map[string][]string{"project": {base}}
						source = "mirror://project/dir%20name/original.tar"
					}
					if eapi != "7" {
						source = "fetch+" + source
						cfg.ApplyRestrictions([]string{"fetch"})
					}
					artifact := testArtifact([]byte("payload"), source)
					_, err = (&Fetcher{}).Acquire(t.Context(), []distfiles.Artifact{artifact}, cfg)
					ln.Close()
					if serverErr := <-done; serverErr != nil {
						t.Fatalf("FTP server %v, client %v", serverErr, err)
					}
					body, readErr := os.ReadFile(filepath.Join(cfg.DistfilesDir, artifact.Name))
					if mode == "abort" {
						if err == nil || !errors.Is(readErr, os.ErrNotExist) {
							t.Fatalf("published incomplete transfer: %v, %v", err, readErr)
						}
					} else if err != nil || readErr != nil || string(body) != "payload" {
						t.Fatalf("download %v, file %q %v", err, body, readErr)
					}
				})
			}
		})
	}
}

func TestTransferManifestBound(t *testing.T) {
	var downloaded int64
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 200000)))}, nil
	})}
	cfg := FetchConfig{DistfilesDir: t.TempDir(), Progress: func(p Progress) {
		if p.Downloaded > downloaded {
			downloaded = p.Downloaded
		}
	}}
	artifact := testArtifact([]byte("xxx"), "https://example.invalid/source.tar")
	_, err := (&Fetcher{Client: client}).Acquire(t.Context(), []distfiles.Artifact{artifact}, cfg)
	if err == nil || downloaded > artifact.Size+1 {
		t.Fatalf("excessive transfer %d bytes: %v", downloaded, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.DistfilesDir, artifact.Name)); !os.IsNotExist(err) {
		t.Fatal("oversized file published")
	}
}

func TestPassivePortValidation(t *testing.T) {
	for _, tc := range []struct {
		code  int
		reply string
		want  int
	}{
		{229, "Passive (!!!2121!)", 2121}, {229, "(|||0|)", 0}, {229, "(|||65536|)", 0},
		{229, "(||!25|)", 0}, {229, "(|||21!)", 0}, {229, "(|||13", 0},
		{227, "(127,0,0,1,255,255)", 65535}, {227, "(127,0,0,1,0,0)", 0},
		{227, "(0,0,0,0,256,0)", 0}, {227, "(127,1,2,3,4)", 0},
	} {
		got, err := parsePassivePort(tc.code, tc.reply)
		if got != tc.want || (err == nil) != (tc.want != 0) {
			t.Errorf("reply %q: %d %v", tc.reply, got, err)
		}
	}
}

func TestFTPContextCancellation(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() {
		_, err := (&Fetcher{}).Acquire(ctx, []distfiles.Artifact{testArtifact([]byte("payload"), "ftp://"+server.Addr().String()+"/file")}, FetchConfig{DistfilesDir: dir})
		done <- err
	}()
	if err := server.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := server.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("FTP stayed blocked on the greeting")
	}
}
