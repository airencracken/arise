package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

// ROOT can name a mounted system. Build tools still come from the
// installation running Arise, including its own Prefix if present.
func commandBuildRoots() *rebuild.RebuildConfig {
	root := commandEnv("ROOT", "/")
	return &rebuild.RebuildConfig{
		RootDir: root, VdbDir: *vdbDir, EPrefix: targetPrefix(),
		BrootDir: filepath.Join("/", builtInPrefix), SysrootDir: commandEnv("SYSROOT", root),
	}
}

type buildDatabase struct {
	domain resolve.DependencyDomain
	path   string
}

func buildDatabases(roots *rebuild.RebuildConfig) ([]buildDatabase, error) {
	if !filepath.IsAbs(roots.RootDir) || !filepath.IsAbs(roots.SysrootDir) || !filepath.IsAbs(roots.BrootDir) {
		return nil, fmt.Errorf("ROOT, SYSROOT and the build host path must be absolute")
	}
	sdk, host := roots.DependencyVDBs("9")
	legacy, _ := roots.DependencyVDBs("7")
	var result []buildDatabase
	if host != roots.VdbDir {
		result = append(result, buildDatabase{resolve.DomainBROOT, host})
	}
	if sdk != roots.VdbDir {
		result = append(result, buildDatabase{resolve.DomainSYSROOT, sdk})
	}
	if legacy != sdk {
		result = append(result, buildDatabase{resolve.DomainSYSROOT7, legacy})
	}
	return result, nil
}

// Use exactly the records that were hashed to supply the resolver. Do
// not splice build tools into the target installed set or its world file.
func scanBuildDatabases(dbs []buildDatabase, cfg *resolve.ResolveConfig) (string, error) {
	if len(dbs) == 0 {
		return "", nil
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	seen := make(map[string][]vdb.Package)
	if cfg != nil {
		cfg.InstalledByDomain = make(map[resolve.DependencyDomain]*resolve.DepGraph)
	}
	for _, db := range dbs {
		packages, found := seen[db.path]
		if !found {
			var err error
			if _, err = os.Stat(db.path); !os.IsNotExist(err) {
				packages, err = vdb.ScanResolverState(db.path)
				if err != nil {
					return "", fmt.Errorf("%s database %q: %w", db.domain, db.path, err)
				}
			}
			seen[db.path] = packages
		}
		if err := encoder.Encode([]any{db.domain, db.path, packages}); err != nil {
			return "", err
		}
		if cfg == nil {
			continue
		}
		nodes := make(graph.ResolverNodes)
		for _, pkg := range packages {
			cp := pkg.CP()
			if nodes[cp] == nil {
				nodes[cp] = &graph.PkgNode{}
			}
			nodes[cp].InstalledVersions = append(nodes[cp].InstalledVersions, pkg)
		}
		cfg.InstalledByDomain[db.domain] = nodes.ToResolveGraph()
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func prepareBuildDatabases(roots *rebuild.RebuildConfig, cfg *resolve.ResolveConfig) (func() error, error) {
	dbs, err := buildDatabases(roots)
	if err != nil || len(dbs) == 0 {
		return nil, err
	}
	digest, err := scanBuildDatabases(dbs, cfg)
	if err != nil {
		return nil, err
	}
	cfg.BuildRootsSHA256 = digest
	return func() error {
		current, err := scanBuildDatabases(dbs, nil)
		if err != nil {
			return err
		}
		if current != digest {
			return &planChangeError{reason: "The build host or sysroot changed after resolution. Review a fresh plan."}
		}
		return nil
	}, nil
}
