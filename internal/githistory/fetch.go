package githistory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage"
)

const maxPackBytes = 128 << 20

// FetchOptions is opt-in. An empty URL selects the checkout's origin.
type FetchOptions struct {
	URL    string
	client *http.Client
}

type FetchInfo struct {
	Source string `json:"source"`
	Anchor string `json:"anchor"`
	Depth  int    `json:"depth"`
	Bytes  int64  `json:"pack_bytes"`
}

func fetchSource(repo *git.Repository, raw string) (*url.URL, error) {
	if raw == "" {
		cfg, err := repo.Config()
		if err != nil {
			return nil, errors.New("cannot read repository configuration")
		}
		origin := cfg.Remotes["origin"]
		if origin == nil || len(origin.URLs) != 1 {
			return nil, errors.New("expected one origin URL. Specify a trusted mirror with --repo-url before rescue")
		}
		raw = origin.URLs[0]
	}
	if filepath.IsAbs(raw) {
		return &url.URL{Scheme: "file", Path: raw}, nil
	}
	u, err := url.Parse(raw)
	if err == nil && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" {
		if u.Scheme == "https" && u.Hostname() != "" && !strings.ContainsAny(u.Path, "?#\r\n") {
			return u, nil
		}
		if u.Scheme == "file" && u.Host == "" && filepath.IsAbs(u.Path) {
			return u, nil
		}
	}
	return nil, errors.New("history requires an HTTPS URL without credentials, query, or fragment, or an absolute local mirror path. Set --repo-url before rescue")
}

// Only look up objects missing from the temporary pack in the local store.
// Writes, including pack indexing, always go to the disposable repository.
type historyStore struct {
	storage.Storer
	local storage.Storer
}

func (s historyStore) EncodedObject(t plumbing.ObjectType, h plumbing.Hash) (plumbing.EncodedObject, error) {
	obj, err := s.Storer.EncodedObject(t, h)
	if errors.Is(err, plumbing.ErrObjectNotFound) {
		return s.local.EncodedObject(t, h)
	}
	return obj, err
}

func (f *FetchOptions) extend(ctx context.Context, local *git.Repository, anchor plumbing.Hash, info *FetchInfo, dir string) (*git.Repository, []plumbing.Hash, error) {
	u, err := fetchSource(local, f.URL)
	if err != nil {
		return nil, nil, err
	}
	if u.Scheme == "file" {
		info.Source = "local mirror"
		mirror, err := git.PlainOpenWithOptions(u.Path, &git.PlainOpenOptions{EnableDotGitCommonDir: true})
		if err != nil {
			return nil, nil, errors.New("cannot open the local Git mirror")
		}
		if _, err := mirror.CommitObject(anchor); err != nil {
			return nil, nil, fmt.Errorf("local mirror lacks pinned commit %s", anchor)
		}
		boundary, err := mirror.Storer.Shallow()
		if slices.Contains(boundary, anchor) {
			return nil, nil, errors.New("local mirror ends at the same shallow boundary")
		}
		return mirror, boundary, err
	}
	info.Source = u.Host
	scratch, err := git.PlainInit(dir, true)
	if err != nil {
		return nil, nil, err
	}
	boundary, err := f.download(ctx, u, anchor, info, scratch)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, err
	}
	combined, err := git.Open(historyStore{scratch.Storer, local.Storer}, nil)
	return combined, boundary, err
}

// Ask for exactly the existing shallow commit and its ancestors. A branch
// name can advance during an upgrade. Never substitute its current tip.
// Request a self-contained pack (no thin deltas) and reuse unchanged objects.
func (f *FetchOptions) download(ctx context.Context, u *url.URL, anchor plumbing.Hash, info *FetchInfo, scratch *git.Repository) ([]plumbing.Hash, error) {
	ep, err := transport.NewEndpoint(strings.TrimRight(u.String(), "/"))
	if err != nil {
		return nil, errors.New("invalid Git HTTPS endpoint")
	}
	client := githttp.NewClientWithOptions(f.client, &githttp.ClientOptions{RedirectPolicy: githttp.NoFollowRedirects})
	session, err := client.NewUploadPackSession(ep, nil)
	if err != nil {
		return nil, errors.New("cannot open HTTPS history source")
	}
	defer session.Close()
	advert, err := session.AdvertisedReferencesContext(ctx)
	if err != nil {
		return nil, errors.New("cannot read HTTPS Git origin. Check connectivity, certificates, and the mirror URL")
	}
	if !advert.Capabilities.Supports(capability.Shallow) {
		return nil, errors.New("Git server does not support a depth-limited fetch")
	}
	req := packp.NewUploadPackRequest()
	req.Wants = []plumbing.Hash{anchor}
	req.Shallows = []plumbing.Hash{anchor}
	req.Haves = []plumbing.Hash{anchor}
	req.Depth = packp.DepthCommits(info.Depth)
	for _, cap := range []capability.Capability{capability.Shallow, capability.NoProgress, capability.OFSDelta} {
		if advert.Capabilities.Supports(cap) {
			if err := req.Capabilities.Set(cap); err != nil {
				return nil, err
			}
		}
	}
	resp, err := session.UploadPack(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch older history at %s. Use --repo-url with a mirror containing the pinned commit", anchor)
	}
	defer resp.Close()
	if !slices.Contains(resp.Unshallows, anchor) {
		return nil, errors.New("Git server did not supply history beyond the pinned shallow boundary")
	}
	body := &io.LimitedReader{R: resp, N: maxPackBytes + 1}
	err = packfile.UpdateObjectStorage(scratch.Storer, body)
	info.Bytes = maxPackBytes + 1 - body.N
	if info.Bytes > maxPackBytes {
		return nil, errors.New("Git history exceeds the 128 MiB pack limit. Reduce --commits or use a local mirror")
	}
	if err != nil {
		return nil, errors.New("cannot store or verify the downloaded Git pack. Check temporary space and retry")
	}
	return resp.Shallows, nil
}

func (s *Search) extend(ctx context.Context, fetch *FetchOptions, repo *git.Repository, anchor plumbing.Hash) (*git.Repository, []plumbing.Hash, func() error, error) {
	dir, err := os.MkdirTemp("", "arise-history-")
	if err != nil {
		return nil, nil, nil, err
	}
	s.Fetch = &FetchInfo{Anchor: anchor.String(), Depth: s.Limit - s.Visited + 1}
	older, boundary, err := fetch.extend(ctx, repo, anchor, s.Fetch, dir)
	return older, boundary, func() error { return os.RemoveAll(dir) }, err
}
