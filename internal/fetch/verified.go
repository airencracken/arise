package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/distfiles"
)

// ManualFetchRequiredError reports a Manifest artifact which is unavailable
// while RESTRICT=fetch forbids automatic acquisition.
type ManualFetchRequiredError struct {
	Artifact    string
	Destination string
	Cause       error
}

func (e *ManualFetchRequiredError) Error() string {
	return fmt.Sprintf("fetch: %s requires manual acquisition: %v", e.Artifact, e.Cause)
}

func (e *ManualFetchRequiredError) Unwrap() error { return e.Cause }

// Fetcher owns process-wide acquisition coordination. Callers sharing a
// Fetcher never download the same Manifest identity concurrently.
type Fetcher struct {
	Client *http.Client

	mu       sync.Mutex
	inflight map[string]chan struct{}
}

// AcquireManifest is the shared preparation entry point for fetch-only and
// normal builds. It joins enabled SRC_URI entries to Manifest identities and
// returns the verified artifact set consumed by phase execution.
func (f *Fetcher) AcquireManifest(ctx context.Context, manifestPath, srcURI string, use map[string]bool, cfg FetchConfig) (distfiles.VerifiedSet, error) {
	manifest, err := os.Open(manifestPath)
	if err != nil {
		return distfiles.VerifiedSet{}, fmt.Errorf("fetch: open Manifest: %w", err)
	}
	artifacts, planErr := distfiles.PlanForEAPI(manifest, srcURI, use, cfg.EAPI)
	closeErr := manifest.Close()
	if planErr != nil {
		return distfiles.VerifiedSet{}, fmt.Errorf("fetch: plan verified sources: %w", planErr)
	}
	if closeErr != nil {
		return distfiles.VerifiedSet{}, fmt.Errorf("fetch: close Manifest: %w", closeErr)
	}
	return f.Acquire(ctx, artifacts, cfg)
}

// Acquire returns only after every artifact exists in DISTDIR and passes its
// Manifest size and digest checks.
func (f *Fetcher) Acquire(ctx context.Context, artifacts []distfiles.Artifact, cfg FetchConfig) (distfiles.VerifiedSet, error) {
	cfg.defaults()
	directory := cfg.Destination
	if directory == "" {
		return distfiles.VerifiedSet{}, fmt.Errorf("fetch: DISTDIR must be specified")
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return distfiles.VerifiedSet{}, fmt.Errorf("fetch: create DISTDIR: %w", err)
	}
	// Reject invalid prefixes before the first download, even on cache hits.
	for _, artifact := range artifacts {
		if artifact.Name == "" || artifact.Name == "." || artifact.Name == ".." || filepath.Base(artifact.Name) != artifact.Name || filepath.IsAbs(artifact.Name) || artifact.Size < 0 {
			return distfiles.VerifiedSet{}, fmt.Errorf("fetch: invalid artifact %q", artifact.Name)
		}
		for _, uri := range artifact.Sources {
			if _, _, err := depstring.SourceLocation(uri, cfg.EAPI); err != nil {
				return distfiles.VerifiedSet{}, err
			}
		}
	}
	var pending []error
	for _, artifact := range artifacts {
		if err := f.acquireOne(ctx, directory, artifact, cfg); err != nil {
			var required *ManualFetchRequiredError
			if !errors.As(err, &required) {
				return distfiles.VerifiedSet{}, errors.Join(append(pending, err)...)
			}
			// A missing manual file does not prevent a later fetch+ source.
			pending = append(pending, err)
		}
	}
	if len(pending) != 0 {
		return distfiles.VerifiedSet{}, errors.Join(pending...)
	}
	return distfiles.VerifiedSet{Directory: directory, Artifacts: append([]distfiles.Artifact(nil), artifacts...)}, nil
}

func (f *Fetcher) acquireOne(ctx context.Context, directory string, artifact distfiles.Artifact, cfg FetchConfig) error {
	// Only share the wait for a destination. A completed attempt may
	// have different restrictions or hashes, and timestamps cannot prove
	// the contents are unchanged between calls.
	key := filepath.Join(directory, artifact.Name)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		f.mu.Lock()
		if running := f.inflight[key]; running != nil {
			f.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-running:
				continue
			}
		}
		if f.inflight == nil {
			f.inflight = make(map[string]chan struct{})
		}
		done := make(chan struct{})
		f.inflight[key] = done
		f.mu.Unlock()

		err := f.acquireLeader(ctx, directory, artifact, cfg)
		f.mu.Lock()
		delete(f.inflight, key)
		close(done)
		f.mu.Unlock()
		return err
	}
}

func (f *Fetcher) acquireLeader(ctx context.Context, directory string, artifact distfiles.Artifact, cfg FetchConfig) error {
	unlock, err := acquireArtifactLock(ctx, directory, artifact.Name)
	if err != nil {
		return err
	}
	defer unlock()
	destination := filepath.Join(directory, artifact.Name)
	verifyErr := distfiles.Verify(destination, artifact)
	if verifyErr == nil {
		reportProgress(cfg, Progress{Stage: ProgressCached, Artifact: artifact.Name, Downloaded: artifact.Size, Total: artifact.Size})
		return nil
	}
	reportProgress(cfg, Progress{Stage: ProgressChecking, Artifact: artifact.Name, Total: artifact.Size})
	if cfg.ManualOnly {
		return &ManualFetchRequiredError{Artifact: artifact.Name, Destination: destination, Cause: verifyErr}
	}
	if len(artifact.Sources) == 0 {
		return fmt.Errorf("fetch: %s is not verified and has no source URI", artifact.Name)
	}
	var failures []error
	var sources, automaticMirrors []string
	allowMirrors := !cfg.restrictFetch && !cfg.restrictMirror
	for _, raw := range artifact.Sources {
		uri, override, err := depstring.SourceLocation(raw, cfg.EAPI)
		if err != nil {
			return err
		}
		if cfg.restrictFetch && override == "" {
			continue
		}
		if override == "mirror" {
			allowMirrors = true
		}
		sources = append(sources, uri)
	}
	if cfg.restrictFetch && len(sources) == 0 {
		return &ManualFetchRequiredError{Artifact: artifact.Name, Destination: destination, Cause: verifyErr}
	}
	if allowMirrors && !cfg.RestrictMirrors {
		automaticMirrors = automaticGentooSources(artifact.Name, cfg)
	}
	var endpoints []string
	if !cfg.PrimaryURI {
		endpoints = append(endpoints, automaticMirrors...)
	}
	for _, source := range sources {
		expanded, err := expandMirrorSource(source, cfg)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		endpoints = append(endpoints, expanded...)
	}
	if cfg.PrimaryURI {
		endpoints = append(endpoints, automaticMirrors...)
	}
	seen := make(map[string]bool)
	for _, endpoint := range endpoints {
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		if err := f.downloadVerified(ctx, endpoint, destination, artifact, cfg); err != nil {
			failures = append(failures, err)
			continue
		}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return &sourcesFailedError{artifact: artifact.Name, destination: destination, failures: failures}
}

func (f *Fetcher) transfer(ctx context.Context, source string, cfg FetchConfig, receive func(io.Reader) error) error {
	u, err := url.Parse(source)
	if err != nil || !downloadURL(u) {
		return fmt.Errorf("unsupported download URL")
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	if u.Scheme == "ftp" {
		return transferFTP(ctx, u, receive)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return fmt.Errorf("prepare %s: %w", source, err)
	}
	// Ask for the exact representation named by the Manifest. Otherwise
	// net/http may negotiate gzip and silently decompress a .gz distfile.
	request.Header.Set("Accept-Encoding", "identity")
	client := f.Client
	if client == nil {
		client = &http.Client{Timeout: cfg.Timeout}
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return receive(response.Body)
}

func (f *Fetcher) downloadVerified(ctx context.Context, source, destination string, artifact distfiles.Artifact, cfg FetchConfig) error {
	reportProgress(cfg, Progress{Stage: ProgressDownload, Artifact: artifact.Name, Source: source, Total: artifact.Size})
	temporary, err := os.CreateTemp(filepath.Dir(destination), "."+artifact.Name+".part-*")
	if err != nil {
		return fmt.Errorf("fetch: create temporary distfile: %w", err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		temporary.Close()
		if !committed {
			os.Remove(temporaryPath)
		}
	}()
	reader := &progressReader{artifact: artifact, source: source, progress: cfg.Progress}
	err = f.transfer(ctx, source, cfg, func(body io.Reader) error {
		reader.reader = body
		if _, err := io.Copy(temporary, io.LimitReader(reader, artifact.Size)); err != nil {
			return err
		}
		// Probe one more byte without ever writing excess data to DISTDIR.
		var extra [1]byte
		if n, err := io.ReadFull(reader, extra[:]); n != 0 {
			return fmt.Errorf("distfile exceeds Manifest size %d", artifact.Size)
		} else if err != io.EOF {
			return err
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("download %s: %w", source, err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("fetch: sync temporary distfile: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("fetch: close temporary distfile: %w", err)
	}
	reportProgress(cfg, Progress{Stage: ProgressVerifying, Artifact: artifact.Name, Source: source, Downloaded: reader.downloaded, Total: artifact.Size})
	if err := distfiles.Verify(temporaryPath, artifact); err != nil {
		return fmt.Errorf("download %s: %w", source, err)
	}
	if err := os.Chmod(temporaryPath, 0o644); err != nil {
		return fmt.Errorf("fetch: set distfile permissions: %w", err)
	}
	if err := os.Rename(temporaryPath, destination); err != nil {
		return fmt.Errorf("fetch: commit verified distfile: %w", err)
	}
	committed = true
	reportProgress(cfg, Progress{Stage: ProgressComplete, Artifact: artifact.Name, Source: source, Downloaded: artifact.Size, Total: artifact.Size})
	return nil
}

func reportProgress(cfg FetchConfig, progress Progress) {
	if cfg.Progress != nil {
		cfg.Progress(progress)
	}
}

type progressReader struct {
	reader     io.Reader
	artifact   distfiles.Artifact
	source     string
	progress   func(Progress)
	downloaded int64
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	count, err := r.reader.Read(buffer)
	r.downloaded += int64(count)
	if count != 0 && r.progress != nil {
		r.progress(Progress{Stage: ProgressDownload, Artifact: r.artifact.Name, Source: r.source, Downloaded: r.downloaded, Total: r.artifact.Size})
	}
	return count, err
}
