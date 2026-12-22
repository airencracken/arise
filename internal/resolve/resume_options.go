package resolve

import (
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/jobserver"
)

// ResumeOptions records the execution context along with package progress.
// The target root and configuration must match before the command can resume.
type ResumeOptions struct {
	RecoverySetID    string  `json:"recovery_set_id,omitempty"`
	PythonRepair     string  `json:"python_repair,omitempty"`
	Ask              bool    `json:"ask,omitempty"`
	Version          int     `json:"version"`
	Root             string  `json:"root"`
	VDB              string  `json:"vdb"`
	ConfigRoot       string  `json:"config_root"`
	WorldFile        string  `json:"world_file"`
	BinpkgDir        string  `json:"binpkg_dir"`
	Strictness       string  `json:"strictness,omitempty"`
	BuildPkg         bool    `json:"buildpkg"`
	BuildPkgOnly     bool    `json:"buildpkgonly"`
	UsePkg           bool    `json:"usepkg"`
	UsePkgOnly       bool    `json:"usepkgonly"`
	GetBinPkg        bool    `json:"getbinpkg"`
	GetBinPkgOnly    bool    `json:"getbinpkgonly"`
	RespectUse       bool    `json:"binpkg_respect_use"`
	RequireSignature bool    `json:"binpkg_require_signature"`
	TrustedKeyring   string  `json:"binpkg_trusted_keyring"`
	Jobs             int     `json:"jobs"`
	SmartJobs        bool    `json:"smart_jobs,omitempty"`
	CompilerJobs     int     `json:"compiler_jobs,omitempty"`
	JobsMemoryMiB    int64   `json:"jobs_memory_mib,omitempty"`
	JobsCPUs         int64   `json:"jobs_cpus,omitempty"`
	SpaceReserve     int     `json:"jobs_tmpdir_require_free_gb"`
	LoadAverage      float64 `json:"load_average"`
}

func validateResumeOptions(o *ResumeOptions) error {
	if o == nil {
		return nil
	}
	if o.RecoverySetID != "" {
		if id, err := hex.DecodeString(o.RecoverySetID); err != nil || len(id) != 16 {
			return fmt.Errorf("invalid recovery set ID in saved resume options")
		}
	}
	if o.Strictness != "" {
		if _, err := ParseStrictness(o.Strictness); err != nil {
			return fmt.Errorf("invalid strictness in saved resume options: %w", err)
		}
	}
	if err := buildusage.CheckLimits(o.SmartJobs, o.JobsMemoryMiB, o.JobsCPUs); err != nil {
		return err
	}
	if o.CompilerJobs < 0 || o.CompilerJobs > jobserver.MaxJobs || o.Version != 1 || o.Jobs < 0 || o.SpaceReserve < 0 || o.LoadAverage < 0 ||
		math.IsNaN(o.LoadAverage) || math.IsInf(o.LoadAverage, 0) {
		return fmt.Errorf("invalid saved resume options")
	}
	for _, path := range []string{o.Root, o.VDB, o.ConfigRoot, o.WorldFile, o.BinpkgDir} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(path, "\x00\r\n") {
			return fmt.Errorf("invalid path in saved resume options")
		}
	}
	if o.TrustedKeyring != "" && (!filepath.IsAbs(o.TrustedKeyring) || strings.ContainsAny(o.TrustedKeyring, "\x00\r\n")) {
		return fmt.Errorf("invalid keyring in saved resume options")
	}
	return nil
}
