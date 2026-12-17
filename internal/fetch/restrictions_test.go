package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/distfiles"
)

func TestPMSFetchRestrictions(t *testing.T) {
	const upstream = "https://upstream.example/original"
	const auto = "https://auto.example/distfiles/e9/source.tar"
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, tc := range []struct {
				name, restrict    string
				sources           []string
				want              []string
				manual, selective bool
			}{
				{"fetch implies mirror", "fetch", []string{upstream}, nil, true, false},
				{"explicit mirror", "mirror", []string{"mirror://group/path/original?dl=1"}, []string{"https://group.example/path/original?dl=1"}, false, false},
				{"restricted explicit mirror", "fetch", []string{"mirror://group/path/original"}, nil, true, false},
				{"renamed automatic", "", []string{upstream}, []string{auto}, false, false},
				{"fetch override", "fetch", []string{"fetch+" + upstream}, []string{upstream}, false, true},
				{"fetch does not lift mirror", "mirror", []string{"fetch+" + upstream}, []string{upstream}, false, true},
				{"named group override", "fetch mirror", []string{"fetch+mirror://group/path/original"}, []string{"https://group.example/path/original"}, false, true},
				{"mirror lifts both", "fetch mirror", []string{"mirror+" + upstream}, []string{auto}, false, true},
				{"later exception", "fetch", []string{"https://forbidden.example/original", "fetch+" + upstream}, []string{upstream}, false, true},
				{"primary", "fetch primaryuri", []string{"mirror+" + upstream}, []string{upstream}, false, true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var requests []string
					client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
						requests = append(requests, r.URL.String())
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
					})}
					cfg := FetchConfig{EAPI: eapi, DistfilesDir: t.TempDir(), GentooMirrors: []string{"https://auto.example"}, MirrorGroups: map[string][]string{"group": {"https://group.example"}}}
					cfg.ApplyRestrictions(strings.Fields(tc.restrict))
					_, err := (&Fetcher{Client: client}).Acquire(t.Context(), []distfiles.Artifact{testArtifact([]byte("ok"), tc.sources...)}, cfg)
					if tc.selective && eapi == "7" {
						if err == nil || len(requests) != 0 || !strings.Contains(err.Error(), "EAPI") {
							t.Fatalf("invalid selective URI: %v %v", requests, err)
						}
						return
					}
					var manual *ManualFetchRequiredError
					if !slices.Equal(requests, tc.want) || errors.As(err, &manual) != tc.manual || !tc.manual && err != nil {
						t.Fatalf("requests %v, want %v, error %v", requests, tc.want, err)
					}
				})
			}
		})
	}
}

func TestSelectiveFetchDoesNotLeakPermission(t *testing.T) {
	cfg := FetchConfig{EAPI: "8", DistfilesDir: t.TempDir(), GentooMirrors: []string{"https://forbidden.example"}}
	cfg.ApplyRestrictions([]string{"fetch"})
	var calls []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})}
	a := testArtifact([]byte("ok"), "manual.tar")
	a.Name = "manual.tar"
	b := testArtifact([]byte("ok"), "fetch+https://allowed.example/original", "https://forbidden.example")
	f := &Fetcher{Client: client}
	_, err := f.Acquire(context.Background(), []distfiles.Artifact{a, b}, cfg)
	var manual *ManualFetchRequiredError
	if !errors.As(err, &manual) || manual.Artifact != a.Name || !slices.Equal(calls, []string{"https://allowed.example/original"}) {
		t.Fatalf("requests %v, manual %v", calls, err)
	}
	if data, err := os.ReadFile(filepath.Join(cfg.DistfilesDir, b.Name)); err != nil || string(data) != "ok" {
		t.Fatalf("allowed file: %q %v", data, err)
	}
	cfg.DistfilesDir = t.TempDir()
	cfg.ManualOnly = true
	_, err = f.Acquire(t.Context(), []distfiles.Artifact{b}, cfg)
	if !errors.As(err, &manual) || len(calls) != 1 {
		t.Fatalf("manual-only override: %v %v", calls, err)
	}
}

// The signal establishes that the second call has reached the in-flight
// wait. No sleep or assumption about goroutine scheduling is needed.
type waitingFetchContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *waitingFetchContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestSharedDistfileIndependentPolicy(t *testing.T) {
	cfg := FetchConfig{EAPI: "9", DistfilesDir: t.TempDir()}
	cfg.ApplyRestrictions([]string{"fetch"})
	entered, release := make(chan struct{}), make(chan struct{})
	f := &Fetcher{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "allowed.example" {
			return nil, errors.New("wrong endpoint")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
	})}}
	manual := cfg
	manual.Progress = func(p Progress) {
		if p.Stage == ProgressChecking {
			close(entered)
			<-release
		}
	}
	first := make(chan error, 1)
	go func() {
		_, err := f.Acquire(t.Context(), []distfiles.Artifact{testArtifact([]byte("ok"), "source.tar")}, manual)
		first <- err
	}()
	select {
	case <-entered:
	case err := <-first:
		t.Fatal(err)
	}
	waiter := &waitingFetchContext{Context: t.Context(), waiting: make(chan struct{})}
	second := make(chan error, 1)
	go func() {
		_, err := f.Acquire(waiter, []distfiles.Artifact{testArtifact([]byte("ok"), "fetch+https://allowed.example/source.tar")}, cfg)
		second <- err
	}()
	select {
	case <-waiter.waiting:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("concurrent fetch never waited")
	}
	close(release)
	var required *ManualFetchRequiredError
	if err := <-first; !errors.As(err, &required) {
		t.Fatalf("manual fetch: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("the allowed source inherited a different recipe's failure: %v", err)
	}
}

func TestDistfileCacheIdentity(t *testing.T) {
	for _, mode := range []string{"symlink", "same size and mtime", "progress replacement"} {
		t.Run(mode, func(t *testing.T) {
			cfg := FetchConfig{DistfilesDir: t.TempDir(), ManualOnly: true}
			artifacts := []distfiles.Artifact{testArtifact([]byte("good"))}
			file := filepath.Join(cfg.DistfilesDir, artifacts[0].Name)
			if err := os.WriteFile(file, []byte("good"), 0644); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			f := &Fetcher{}
			if mode == "progress replacement" {
				cfg.Progress = func(p Progress) {
					if p.Stage == ProgressCached {
						if err := os.WriteFile(file, []byte("evil"), 0644); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if _, err := f.Acquire(t.Context(), artifacts, cfg); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "symlink":
				if err := os.Rename(file, file+".other"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(file+".other", file); err != nil {
					t.Fatal(err)
				}
			case "same size and mtime":
				if err := os.WriteFile(file, []byte("evil"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.Acquire(t.Context(), artifacts, cfg); err == nil {
				t.Fatal("reused stale verification")
			}
		})
	}
}

func TestFailedOverrideDoesNotTryRestrictedFallback(t *testing.T) {
	cfg := FetchConfig{EAPI: "9", DistfilesDir: t.TempDir(), GentooMirrors: []string{"https://forbidden.example"}}
	cfg.ApplyRestrictions([]string{"fetch"})
	var requests []string
	f := &Fetcher{Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		return nil, errors.New("unavailable")
	})}}
	_, err := f.Acquire(t.Context(), []distfiles.Artifact{testArtifact([]byte("ok"), "fetch+https://allowed.example/file", "https://forbidden.example/file")}, cfg)
	if err == nil || !slices.Equal(requests, []string{"https://allowed.example/file"}) {
		t.Fatalf("requests %v error %v", requests, err)
	}
}

// PMS 7 section 8.2.10 permits only mirrors for a bare filename. A
// percent sign in a DIST name is literal and need not start a URL escape.
func TestPMSFlatFilename(t *testing.T) {
	t.Run("7", checkFlatFilename)
}

func checkFlatFilename(t *testing.T) {
	const name = "source%zz.tar"
	for _, restriction := range []string{"", "mirror", "fetch"} {
		var requests []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests = append(requests, r.URL.String())
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})}
		cfg := FetchConfig{EAPI: "7", DistfilesDir: t.TempDir(), GentooMirrors: []string{"https://mirror.example"}}
		cfg.ApplyRestrictions(strings.Fields(restriction))
		artifact := testArtifact([]byte("ok"), name)
		artifact.Name = name
		_, err := (&Fetcher{Client: client}).Acquire(t.Context(), []distfiles.Artifact{artifact}, cfg)
		var manual *ManualFetchRequiredError
		if restriction == "" {
			if err != nil || len(requests) != 1 || !strings.HasPrefix(requests[0], "https://mirror.example/distfiles/") || !strings.HasSuffix(requests[0], "/source%25zz.tar") {
				t.Errorf("expected literal filename from mirror, got %v, %v", requests, err)
			}
		} else if err == nil || len(requests) != 0 || (restriction == "fetch") != errors.As(err, &manual) {
			t.Errorf("RESTRICT=%s: requests=%v, error=%v", restriction, requests, err)
		}
	}
}
