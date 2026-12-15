package main

import (
	"os"
	"sync"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/resolve"
)

func planResources(actions []resolve.PkgAction, cfg resolve.ResolveConfig) *buildusage.Plan {
	p := &buildusage.Plan{Budget: buildusage.Budget(cfg.JobsMemoryMiB, cfg.JobsCPUs), Costs: make([]buildusage.Cost, len(actions))}
	root, err := os.OpenRoot(commandEnv("ROOT", "/"))
	if err != nil {
		return p
	}
	defer root.Close()
	for i, a := range actions {
		if a.Atom != nil && a.MergeType != "binary" {
			p.Costs[i] = buildusage.Load(root, a.Atom.CP(), a.Repository)
		}
	}
	return p
}

func usageRecorder(enabled bool, root string, progress *terminalProgress) func(resolve.PkgAction, buildusage.Cost) {
	if !enabled {
		return nil
	}
	var warn sync.Once
	return func(a resolve.PkgAction, c buildusage.Cost) {
		sample := buildusage.Sample{Package: a.Atom.CP(), CPV: a.Atom.CPV(), Repository: a.Repository, Peak: c}
		if err := buildusage.Save(root, sample); err != nil {
			warn.Do(func() { progress.notice("WARN", "Could not save build resource history: "+reportText(err.Error())) })
		}
	}
}
