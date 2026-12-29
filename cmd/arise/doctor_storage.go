package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/humansize"
)

type storagePath struct {
	Role      string `json:"role"`
	Path      string `json:"path"`
	Available uint64 `json:"available_bytes"`
	Error     string `json:"error,omitempty"`
}

type storageReport struct {
	Footprint storageFootprint `json:"footprint"`
	Schema    int              `json:"schema"`
	Serial    uint64           `json:"serial_floor_bytes"`
	Second    uint64           `json:"second_job_reserve_bytes"`
	Paths     []storagePath    `json:"paths"`
	Blocked   bool             `json:"blocked"`
}

func inspectStorage(reserve int, available executor.FreeSpace) storageReport {
	serial, second := executor.BuildSpaceThresholds(reserve)
	report := storageReport{Schema: 1, Serial: serial, Second: second, Paths: []storagePath{
		{Role: "work", Path: *workDir}, {Role: "root", Path: commandEnv("ROOT", "/")},
		{Role: "VDB", Path: *vdbDir}, {Role: "downloads", Path: *distfilesDir},
		{Role: "packages", Path: *binpkgDir}, {Role: "journals", Path: *journalDir},
	}}
	for i := range report.Paths {
		entry := &report.Paths[i]
		size, err := available(entry.Path)
		if err != nil {
			entry.Error = err.Error()
			report.Blocked = true
			continue
		}
		entry.Available = size
		if size == 0 || entry.Role == "work" && size < serial {
			report.Blocked = true
		}
	}
	return report
}

func runStorageDoctor() int {
	if *jobsTmpdirRequireFreeGB < 0 {
		fmt.Fprintln(os.Stderr, "doctor storage: negative reserve")
		return 2
	}
	report := inspectStorage(*jobsTmpdirRequireFreeGB, executor.FilesystemAvailableBytes)
	report.Footprint = inspectFootprint(commandContext, *dbPath, filepath.Join(*binpkgDir, ".arise-recovery"), *journalDir)
	if commandContext.Err() != nil {
		return 130
	}
	if *jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	} else {
		fmt.Println(storageSummary(report))
		fmt.Printf("Work directory thresholds: %s serial, %s for a second job.\n", humansize.Bytes(report.Serial), humansize.Bytes(report.Second))
		for _, entry := range report.Paths {
			detail := humansize.Bytes(entry.Available) + " free"
			switch {
			case entry.Error != "":
				detail = reportText(entry.Error)
			case entry.Available == 0:
				detail += " (full)"
			case entry.Role == "work" && entry.Available < report.Serial:
				detail += " (" + humansize.Bytes(report.Serial-entry.Available) + " short, free space or change --work-dir)"
			case entry.Role == "work" && entry.Available < report.Second:
				detail += " (serial builds only)"
			}
			fmt.Printf("%-10s %q  %s\n", entry.Role, entry.Path, detail)
		}
		fmt.Println("Paths can share a filesystem. Individual builds may require more space.")
		report.Footprint.print(os.Stdout)
	}
	if report.Blocked {
		return 1
	}
	return 0
}

func storageSummary(r storageReport) string {
	if r.Blocked {
		return "Storage check failed. Check free space and permissions on the paths below before building."
	}
	for _, p := range r.Paths {
		if p.Role == "work" && p.Available < r.Second {
			return "Arise can build one package at a time. Free " + humansize.Bytes(r.Second-p.Available) + " more in the work directory to allow a second job."
		}
	}
	return "Free space meets the thresholds for parallel builds."
}
