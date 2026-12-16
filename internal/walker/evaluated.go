package walker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/phaseproto"
	"github.com/airencracken/arise/internal/portage"
)

// WalkEvaluatedEbuildRoots indexes existing ebuilds only. PMS 14 permits
// incomplete caches and extra entries. Never merge a separate cache walk
// with this stream: it would resurrect removed packages and stale versions.
func WalkEvaluatedEbuildRoots(ctx context.Context, cacheRoots []string, repositories []portage.RepoEntry) (<-chan *metadata.PackageMetadata, <-chan error) {
	results := make(chan *metadata.PackageMetadata)
	errs := make(chan error, errBufSize)
	workers := min(runtime.GOMAXPROCS(0), 16)
	jobs := make(chan sourceJob, workers)
	// Limit concurrent shell workers independently of the cheaper digest work.
	shells := make(chan struct{}, min(workers, 4))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				record, err := job.load(ctx, shells)
				if err != nil {
					select {
					case errs <- fmt.Errorf("index %s: %w", job.path, err):
					case <-ctx.Done():
						return
					}
				} else if record != nil {
					select {
					case results <- record:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	go func() {
		defer close(results)
		defer close(errs)
		for priority, root := range cacheRoots {
			if ctx.Err() != nil {
				break
			}
			repo := filepath.Dir(filepath.Dir(root))
			name := repositoryName(repo)
			masters := readRepositoryMasters(repo)
			entries := selectTree(repositories, portage.RepoEntry{Name: name, Location: repo, Masters: masters})
			dirs, err := portage.RepositoryLookupDirectories(entries, name)
			if err == nil {
				eclasses := make([]string, len(dirs))
				for i, dir := range dirs {
					eclasses[i] = filepath.Join(dir, "eclass")
				}
				banned, deprecated := readRepositoryEAPIPolicy(repo)
				r := &sourceRepository{
					cache: root, dir: repo, name: name, priority: priority,
					entries: entries, masters: masters, banned: banned, deprecated: deprecated,
					digests: metadata.NewEclassDigests(eclasses...),
				}
				err = walkSources(ctx, repo, dirs, func(file sourceFile) error {
					select {
					case jobs <- sourceJob{r, file}:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			}
			if err != nil && ctx.Err() == nil {
				errs <- fmt.Errorf("repository %s: %w", repo, err)
			}
		}
		close(jobs)
		wg.Wait()
		if err := ctx.Err(); err != nil {
			errs <- err
		}
	}()
	return results, errs
}

type sourceRepository struct {
	entries            []portage.RepoEntry
	cache, dir, name   string
	priority           int
	masters            []string
	banned, deprecated map[string]bool
	digests            *metadata.EclassDigests
	maintainers        maintainerCache
}

type sourceJob struct {
	*sourceRepository
	sourceFile
}

func (job sourceJob) load(ctx context.Context, shells chan struct{}) (*metadata.PackageMetadata, error) {
	source, err := os.ReadFile(job.path)
	if err != nil {
		return nil, err
	}
	level := ebuild.HeaderEAPI(string(source))
	if !eapis.Lookup(level).Executable {
		// PMS 2.1: even a seemingly valid cache cannot authorize an
		// unsupported ebuild. Never source it to discover its EAPI.
		return nil, nil
	}
	record := &metadata.PackageMetadata{Category: job.category, Package: job.pn, Version: job.version, EAPI: level,
		Repository: job.name, RepositoryPath: job.dir, RepositoryPriority: job.priority, OverlayIndex: job.priority,
		RepositoryMasters: job.masters, EAPIBanned: job.banned[level], EAPIDeprecated: job.deprecated[level]}
	if !job.digests.ReadMD5Cache(filepath.Join(job.cache, job.category, job.pn+"-"+job.version), source, record) {
		select {
		case shells <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		record, err = phaseproto.EvaluateMetadata(ctx, record, job.entries)
		<-shells
		if err != nil {
			return nil, err
		}
		if err := metadata.ValidateSourceExpressions(record.Unknown); err != nil {
			return nil, fmt.Errorf("%w: %w", phaseproto.ErrInvalidEbuild, err)
		}
	}
	job.maintainers.attach(record)
	return record, nil
}

// An explicit root identifies a tree even when another checkout has the
// same repo_name. Keep each job's master and eclass lookup bound to it.
func selectTree(entries []portage.RepoEntry, tree portage.RepoEntry) []portage.RepoEntry {
	selected := make([]portage.RepoEntry, 0, len(entries)+1)
	for _, entry := range entries {
		if entry.Name != tree.Name {
			selected = append(selected, entry)
		}
	}
	return append(selected, tree)
}

// RepositoryEntries includes --repo even when it has no repos.conf entry.
func RepositoryEntries(cacheRoots []string, configured []portage.RepoEntry) []portage.RepoEntry {
	entries := append([]portage.RepoEntry(nil), configured...)
	for i := range entries {
		entries[i].Masters = readRepositoryMasters(entries[i].Location)
	}
	for _, root := range cacheRoots {
		directory := filepath.Dir(filepath.Dir(root))
		name := repositoryName(directory)
		found := false
		for _, entry := range entries {
			if entry.Name == name && filepath.Clean(entry.Location) == filepath.Clean(directory) {
				found = true
				break
			}
		}
		if !found {
			entries = append(entries, portage.RepoEntry{Name: name, Location: directory, Masters: readRepositoryMasters(directory)})
		}
	}
	return entries
}

func repositoryName(directory string) string {
	path := filepath.Join(directory, "profiles", "repo_name")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return filepath.Base(directory)
	}
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data))
	}
	return filepath.Base(directory)
}
