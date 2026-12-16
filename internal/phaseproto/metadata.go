package phaseproto

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

// ErrInvalidEbuild identifies a rejected declaration in one version.
// Repository, I/O, sandbox and unclassified worker failures are fatal.
var ErrInvalidEbuild = errors.New("invalid ebuild metadata")

// EvaluateMetadata sources an ebuild and its eclasses in the sandboxed worker
// without executing package phases. It does not consume make.conf, package.env,
// installed USE flags, or other machine-specific metadata inputs.
func EvaluateMetadata(ctx context.Context, source *metadata.PackageMetadata, repositories []portage.RepoEntry) (*metadata.PackageMetadata, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp("", "arise-metadata-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	request, err := ApplyPackagePolicy(Request{
		Protocol: Version, ID: "metadata", Command: "evaluate_metadata", EAPI: source.EAPI,
		Ebuild: filepath.Join(source.RepositoryPath, source.Category, source.Package, source.Package+"-"+source.Version+".ebuild"),
	}, PackagePolicy{
		Repositories: repositories, Repository: source.Repository, CPV: source.CPV(),
		WorkDir: scratch, TempDir: scratch, HomeDir: scratch, SourceDir: scratch,
		RootDir: "/", SysrootDir: "/", BrootDir: "/",
	})
	if err != nil {
		return nil, err
	}
	request.Policy = ExecutionPolicy{Configured: true, Sandbox: true, NetworkSandbox: true}
	events, err := RunBashWorker(ctx, request)
	if err != nil {
		// A process exit status or text in a package log cannot establish
		// the cause. Require the worker's terminal classification.
		if len(events) > 0 {
			last := events[len(events)-1]
			if last.Kind == "result" && last.Class == "eapi-mismatch" && last.ExitCode != nil && *last.ExitCode == 126 {
				return nil, fmt.Errorf("%w: sourced EAPI differs from header %q", ErrInvalidEbuild, source.EAPI)
			}
		}
		var details []string
		for _, event := range events {
			if event.Kind == "log" || event.Kind == "elog" {
				details = append(details, event.Message)
			}
		}
		return nil, fmt.Errorf("evaluate %s::%s: %w: %s", source.CPV(), source.Repository, err, strings.Join(details, "; "))
	}
	return evaluatedMetadata(source, events)
}

// DefinedPhases converts the worker's function names to PMS 7.4 metadata.
// Keep the same spelling for cached metadata, installed packages and GPKG.
func DefinedPhases(functions string) string {
	phases := strings.Fields(functions)
	if len(phases) == 0 {
		return "-"
	}
	for i, phase := range phases {
		phases[i] = strings.TrimPrefix(strings.TrimPrefix(phase, "src_"), "pkg_")
	}
	return strings.Join(phases, " ")
}

func evaluatedMetadata(source *metadata.PackageMetadata, events []Event) (*metadata.PackageMetadata, error) {
	var cache strings.Builder
	for _, event := range events {
		if event.Kind != "metadata" {
			continue
		}
		var value string
		if event.Class == "EAPI" {
			if event.Message != source.EAPI {
				return nil, fmt.Errorf("%w: inconsistent EAPI %q", ErrInvalidEbuild, event.Message)
			}
			value = event.Message
		} else if event.Class == "DEFINED_PHASES" {
			value = DefinedPhases(event.Message)
		} else {
			fields := strings.Fields(event.Message)
			if event.Class == "INHERITED" {
				slices.Sort(fields)
			}
			value = strings.Join(fields, " ")
		}
		fmt.Fprintf(&cache, "%s=%s\n", event.Class, value)
	}
	result, err := metadata.ParseCacheEntry(source.CPV(), []byte(cache.String()))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidEbuild, err)
	}
	if result.EAPI != source.EAPI || result.SLOT == "" {
		return nil, fmt.Errorf("%w: evaluate %s::%s: missing SLOT or inconsistent EAPI", ErrInvalidEbuild, source.CPV(), source.Repository)
	}
	result.Repository, result.RepositoryPath = source.Repository, source.RepositoryPath
	result.RepositoryMasters = append([]string(nil), source.RepositoryMasters...)
	result.RepositoryPriority, result.OverlayIndex = source.RepositoryPriority, source.OverlayIndex
	result.EAPIBanned, result.EAPIDeprecated = source.EAPIBanned, source.EAPIDeprecated
	result.Maintainers = append([]string(nil), source.Maintainers...)
	result.MaintainerNeeded = source.MaintainerNeeded
	return result, nil
}

var ErrSourceMetadata = errors.New("source metadata")

// Source metadata must remain stable across saved environments and phases.
// Run this before consuming the last event for each key as installed data.
func CheckSourceDeclarations(api string, declared map[string]string, events []Event) error {
	for _, event := range events {
		if event.Kind != "metadata" {
			continue
		}
		if old, ok := declared[event.Class]; ok && metadata.SourceFieldChanged(api, event.Class, old, event.Message) {
			return fmt.Errorf("%w changed during the build (%s)", ErrSourceMetadata, event.Class)
		}
		declared[event.Class] = event.Message
	}
	return nil
}

var ErrLicenseFile = errors.New("repository LICENSE")

func checkSourceFingerprint(req Request, events []Event, beforePhase bool) error {
	fields := make(map[string]string)
	if err := CheckSourceDeclarations(req.EAPI, fields, events); err != nil {
		return err
	}
	if metadata.SourceFingerprint(fields) != req.SourceMetadataSHA256 {
		return fmt.Errorf("%w differs from the selected plan for %s before %s", ErrSourceMetadata, req.Ebuild, req.Phase)
	}
	if beforePhase && fields["LICENSE"] != "" {
		names, err := depstring.LicenseNames(fields["LICENSE"], nil)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrLicenseFile, err)
		}
		for _, name := range names {
			if _, err := portage.LicensePath(req.repositoryRoots, name); err != nil {
				return fmt.Errorf("%w for %s: %w", ErrLicenseFile, req.Ebuild, err)
			}
		}
	}
	return nil
}
