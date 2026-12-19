package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/resolve"
)

type remoteBinaryArchive struct {
	host  string
	entry binpkg.PackageIndexEntry
	size  int64
}

func loadRemoteBinaryCandidates(ctx context.Context, cfg *resolve.ResolveConfig) (map[string]remoteBinaryArchive, error) {
	archives := make(map[string]remoteBinaryArchive)
	if !cfg.GetBinPkg && !cfg.GetBinPkgOnly {
		return archives, nil
	}
	if cfg.BinpkgDir == "" {
		cfg.BinpkgDir = "/var/cache/binpkgs"
	}
	var failures []error
	for _, host := range cfg.BinhostURLs {
		index, err := binpkg.FetchBinhostIndex(ctx, host)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", host, err))
			continue
		}
		for _, entry := range index.Packages {
			info, err := binpkg.PackageInfoFromIndex(entry, cfg.BinpkgDir)
			if err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", host, err))
				continue
			}
			if _, exists := archives[info.Path]; exists {
				continue
			}
			archives[info.Path] = remoteBinaryArchive{host: host, entry: entry, size: info.Size}
			cfg.RemoteBinpkgs = append(cfg.RemoteBinpkgs, info)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(archives) == 0 && cfg.GetBinPkgOnly {
		return nil, fmt.Errorf("no usable remote binary metadata: %w", errors.Join(failures...))
	}
	return archives, nil
}

func acquirePlannedBinaries(ctx context.Context, archives map[string]remoteBinaryArchive, actions []resolve.PkgAction, destination string, options *resolve.ResumeOptions) error {
	for _, action := range actions {
		if action.MergeType != "binary" || !action.RemoteBinary {
			continue
		}
		remote, exists := archives[action.BinaryPath]
		if !exists {
			return fmt.Errorf("missing binhost entry for %s", action.BinaryPath)
		}
		info, err := binpkg.PackageInfoFromIndex(remote.entry, destination)
		if err != nil {
			return err
		}
		if action.Atom == nil || info.CPV() != action.Atom.CPV() || info.Slot != action.Slot ||
			(action.Subslot != "" && info.Subslot != action.Subslot) || info.Path != action.BinaryPath {
			return fmt.Errorf("advertised archive differs from selected package %s", action.Atom)
		}
		if _, err := binpkg.AcquireIndexedPackage(ctx, remote.host, destination, remote.entry, binpkg.SignaturePolicy(options.RequireSignature, options.TrustedKeyring)); err != nil {
			return err
		}
	}
	return nil
}
