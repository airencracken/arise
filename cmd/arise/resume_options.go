package main

import (
	"flag"
	"fmt"
	"path/filepath"

	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func currentResumeOptions(cfg resolve.ResolveConfig, root string) (*resolve.ResumeOptions, error) {
	o := &resolve.ResumeOptions{
		Version: 1, Strictness: cfg.Strictness.Recorded(), PythonRepair: cfg.PythonRepair, Ask: cfg.Ask, BuildPkg: cfg.BuildPkg, BuildPkgOnly: cfg.BuildPkgOnly,
		UsePkg: cfg.UsePkg, UsePkgOnly: cfg.UsePkgOnly, GetBinPkg: cfg.GetBinPkg, GetBinPkgOnly: cfg.GetBinPkgOnly,
		RespectUse: cfg.BinpkgRespectUse, RequireSignature: *binpkgRequireSignature, Jobs: cfg.Jobs, SmartJobs: cfg.SmartJobs,
		CompilerJobs: cfg.CompilerJobs, JobsMemoryMiB: cfg.JobsMemoryMiB, JobsCPUs: cfg.JobsCPUs,
		SpaceReserve: *jobsTmpdirRequireFreeGB, LoadAverage: cfg.LoadAverage,
	}
	for _, path := range []struct {
		input string
		dest  *string
	}{
		{root, &o.Root}, {*vdbDir, &o.VDB}, {*portageConfigRoot, &o.ConfigRoot},
		{*worldFile, &o.WorldFile}, {cfg.BinpkgDir, &o.BinpkgDir},
	} {
		var err error
		if *path.dest, err = filepath.Abs(path.input); err != nil {
			return nil, err
		}
	}
	if *binpkgTrustedKeyring != "" {
		var err error
		o.TrustedKeyring, err = filepath.Abs(*binpkgTrustedKeyring)
		if err != nil {
			return nil, err
		}
	}
	return o, nil
}

func restoreResumeOptions(cfg *resolve.ResolveConfig, current, saved *resolve.ResumeOptions, explicit map[string]bool) error {
	if saved == nil && current.PythonRepair != "" {
		return fmt.Errorf("missing executor ownership for python-cleaner checkpoint")
	}
	if saved == nil {
		// Legacy checkpoints predate selectable ordering. Retain the other
		// current options and record PMS on the next checkpoint too.
		if explicit["strictness"] && current.Strictness != "" {
			return fmt.Errorf("--strictness conflicts with the saved resume options (legacy checkpoint uses pms)")
		}
		cfg.Strictness = resolve.StrictnessPMS
		current.Strictness = cfg.Strictness.Recorded()
		return nil
	}
	if saved.PythonRepair != current.PythonRepair {
		return fmt.Errorf("executor checkpoint does not match this Python repair cohort, use the original python-cleaner --resume context")
	}
	if saved.Root != current.Root || saved.VDB != current.VDB || saved.ConfigRoot != current.ConfigRoot || saved.WorldFile != current.WorldFile {
		return fmt.Errorf("saved resume uses a different ROOT, VDB, world file, or Portage configuration")
	}
	for _, setting := range []struct {
		name    string
		changed bool
	}{
		{"strictness", current.Strictness != saved.Strictness},
		{"buildpkg", current.BuildPkg != saved.BuildPkg}, {"buildpkgonly", current.BuildPkgOnly != saved.BuildPkgOnly},
		{"usepkg", current.UsePkg != saved.UsePkg}, {"usepkgonly", current.UsePkgOnly != saved.UsePkgOnly},
		{"getbinpkg", current.GetBinPkg != saved.GetBinPkg}, {"getbinpkgonly", current.GetBinPkgOnly != saved.GetBinPkgOnly},
		{"binpkg-dir", current.BinpkgDir != saved.BinpkgDir}, {"binpkg-respect-use", current.RespectUse != saved.RespectUse},
		{"binpkg-require-signature", current.RequireSignature != saved.RequireSignature},
		{"binpkg-trusted-keyring", current.TrustedKeyring != saved.TrustedKeyring},
		{"compiler-jobs", current.CompilerJobs != saved.CompilerJobs},
		{"jobs-memory-mib", current.JobsMemoryMiB != saved.JobsMemoryMiB}, {"jobs-cpus", current.JobsCPUs != saved.JobsCPUs},
		{"smart-jobs", current.SmartJobs != saved.SmartJobs}, {"jobs", current.Jobs != saved.Jobs}, {"load-average", current.LoadAverage != saved.LoadAverage},
		{"jobs-tmpdir-require-free-gb", current.SpaceReserve != saved.SpaceReserve},
	} {
		if explicit[setting.name] && setting.changed {
			return fmt.Errorf("--%s conflicts with the saved resume options", setting.name)
		}
	}
	cfg.Ask = cfg.Ask || saved.Ask
	cfg.Strictness = resolve.Strictness(strictnessName(saved.Strictness))
	cfg.BuildPkg, cfg.BuildPkgOnly = saved.BuildPkg, saved.BuildPkgOnly
	cfg.UsePkg, cfg.UsePkgOnly = saved.UsePkg, saved.UsePkgOnly
	cfg.GetBinPkg, cfg.GetBinPkgOnly = saved.GetBinPkg, saved.GetBinPkgOnly
	cfg.BinpkgDir, cfg.BinpkgRespectUse = saved.BinpkgDir, saved.RespectUse
	cfg.CompilerJobs = saved.CompilerJobs
	cfg.JobsMemoryMiB, cfg.JobsCPUs = saved.JobsMemoryMiB, saved.JobsCPUs
	cfg.Jobs, cfg.LoadAverage, cfg.SmartJobs = saved.Jobs, saved.LoadAverage, saved.SmartJobs
	return nil
}

func explicitFlags(flags *flag.FlagSet) map[string]bool {
	aliases := map[string]string{
		"b": "buildpkg", "B": "buildpkgonly", "k": "usepkg", "K": "usepkgonly",
		"g": "getbinpkg", "G": "getbinpkgonly", "j": "jobs", "l": "load-average",
	}
	explicit := map[string]bool{}
	flags.Visit(func(setting *flag.Flag) {
		name := setting.Name
		if canonical, ok := aliases[name]; ok {
			name = canonical
		}
		explicit[name] = true
	})
	return explicit
}

func applyResumeBuildOptions(cfg *rebuild.RebuildConfig, o *resolve.ResumeOptions) {
	cfg.BuildPackage = o.BuildPkg || o.BuildPkgOnly
	cfg.BuildOnly = o.BuildPkgOnly
	cfg.PackageDir = o.BinpkgDir
	cfg.BinaryPackageRequireSignature = o.RequireSignature
	cfg.BinaryPackageTrustedKeyring = o.TrustedKeyring
}
