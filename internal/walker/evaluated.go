package walker

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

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
				record, err := job.load(ctx, repositories, shells)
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
			dirs, err := portage.EclassLookupDirectories(repositories, name)
			if err == nil {
				banned, deprecated := readRepositoryEAPIPolicy(repo)
				r := &sourceRepository{
					cache: root, dir: repo, name: name, priority: priority,
					masters: readRepositoryMasters(repo), banned: banned, deprecated: deprecated,
					digests: metadata.NewEclassDigests(dirs...),
				}
				err = r.queue(ctx, jobs)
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
	cache, dir, name   string
	priority           int
	masters            []string
	banned, deprecated map[string]bool
	digests            *metadata.EclassDigests
	maintainers        maintainerCache
}

type sourceJob struct {
	*sourceRepository
	path, category, pf string
}

func (r *sourceRepository) queue(ctx context.Context, jobs chan<- sourceJob) error {
	return filepath.WalkDir(r.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path == r.dir {
			if !d.IsDir() {
				return fmt.Errorf("invalid repository directory")
			}
			return nil
		}
		if d.IsDir() {
			rel, err := filepath.Rel(r.dir, path)
			if err != nil {
				return err
			}
			if strings.HasPrefix(d.Name(), ".") || strings.Count(rel, string(filepath.Separator)) >= 2 {
				return filepath.SkipDir
			}
			switch rel {
			case "metadata", "profiles", "eclass", "licenses", "scripts":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".ebuild") || !d.Type().IsRegular() {
			return nil
		}
		pkgDir := filepath.Dir(path)
		catDir := filepath.Dir(pkgDir)
		if filepath.Dir(catDir) != r.dir || !strings.HasPrefix(d.Name(), filepath.Base(pkgDir)+"-") {
			return nil
		}
		select {
		case jobs <- sourceJob{r, path, filepath.Base(catDir), strings.TrimSuffix(d.Name(), ".ebuild")}:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

func (job sourceJob) load(ctx context.Context, repositories []portage.RepoEntry, shells chan struct{}) (*metadata.PackageMetadata, error) {
	source, err := os.ReadFile(job.path)
	if err != nil {
		return nil, err
	}
	level := ebuild.HeaderEAPI(string(source))
	switch level {
	case "7", "8", "9":
	default:
		// PMS 2.1: even a seemingly valid cache cannot authorize an
		// unsupported ebuild. Never source it to discover its EAPI.
		return nil, nil
	}
	_, pn, version, err := metadata.ParseCPV(job.category + "/" + job.pf)
	if err != nil {
		return nil, err
	}
	if pn != filepath.Base(filepath.Dir(job.path)) {
		return nil, fmt.Errorf("package directory mismatch")
	}
	record := &metadata.PackageMetadata{Category: job.category, Package: pn, Version: version, EAPI: level,
		Repository: job.name, RepositoryPath: job.dir, RepositoryPriority: job.priority, OverlayIndex: job.priority,
		RepositoryMasters: job.masters, EAPIBanned: job.banned[level], EAPIDeprecated: job.deprecated[level]}
	if !job.digests.ReadMD5Cache(filepath.Join(job.cache, job.category, job.pf), source, record) {
		select {
		case shells <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		record, err = phaseproto.EvaluateMetadata(ctx, record, repositories)
		<-shells
		if err != nil {
			return nil, err
		}
	}
	job.maintainers.attach(record)
	return record, nil
}

// RepositoryEntries includes --repo even when it has no repos.conf entry.
func RepositoryEntries(cacheRoots []string, configured []portage.RepoEntry) []portage.RepoEntry {
	entries := append([]portage.RepoEntry(nil), configured...)
	for i := range entries {
		entries[i].Masters = readRepositoryMasters(entries[i].Location)
	}
	for _, root := range cacheRoots {
		directory := filepath.Dir(filepath.Dir(root))
		found := false
		for _, entry := range entries {
			if filepath.Clean(entry.Location) == filepath.Clean(directory) {
				found = true
				break
			}
		}
		if !found {
			entries = append(entries, portage.RepoEntry{Name: repositoryName(directory), Location: directory, Masters: readRepositoryMasters(directory)})
		}
	}
	return entries
}

func repositoryName(directory string) string {
	if data, err := os.ReadFile(filepath.Join(directory, "profiles", "repo_name")); err == nil && strings.TrimSpace(string(data)) != "" {
		return strings.TrimSpace(string(data))
	}
	return filepath.Base(directory)
}
