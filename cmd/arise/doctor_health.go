package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/humansize"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/resolve"
)

type healthReport struct {
	rescueReport
	Status     string  `json:"status"`
	Next       string  `json:"next_check,omitempty"`
	WorkFree   *uint64 `json:"work_free_bytes,omitempty"`
	SerialOnly bool    `json:"serial_only"`
}

type healthPaths struct {
	root, db, journals, resume, work string
	reserve                          int
}

func currentHealthPaths() healthPaths {
	return healthPaths{commandEnv("ROOT", "/"), *vdbDir, *journalDir, *resumeFile, *workDir, *jobsTmpdirRequireFreeGB}
}

func runHealthDoctor(stdout, stderr io.Writer) int {
	paths := currentHealthPaths()
	if paths.reserve < 0 {
		fmt.Fprintln(stderr, "doctor health: negative space reserve")
		return 2
	}
	report, err := diagnoseHealth(commandContext, paths)
	if err == nil {
		if *jsonOutput {
			err = json.NewEncoder(stdout).Encode(report)
		} else {
			_, err = io.WriteString(stdout, report.text(*verbose))
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "doctor health:", err)
		return 1
	}
	if len(report.Findings) > 0 {
		return 1
	}
	return 0
}

// Reuse the rescue inventory and all checks derived from it. No profile,
// index, target runtime, or extra inventory for a summary count.
func diagnoseHealth(ctx context.Context, p healthPaths) (healthReport, error) {
	if p.reserve < 0 {
		return healthReport{}, fmt.Errorf("negative space reserve")
	}
	tree, err := os.OpenRoot(p.root)
	if err != nil {
		return healthReport{}, err
	}
	defer tree.Close()
	r := healthReport{Status: "clear"}
	rescue, err := diagnoseRescue(ctx, p.root, p.db)
	if err != nil {
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		rescue.DependenciesChecked = false
		rescue.Findings = append(rescue.Findings, rescueFinding{"vdb", p.db, err.Error(), "arise doctor vdb"})
	}
	r.rescueReport = rescue
	r.inspectJournals(tree, p)
	r.inspectCheckpoint(tree, p)
	r.inspectWork(tree, p)
	r.inspectConfig(ctx, tree)
	if err := ctx.Err(); err != nil {
		return healthReport{}, err
	}
	if len(r.Findings) > 0 {
		r.Status = "attention"
		// Keep the first JSON finding, first printed group, and suggested
		// check in sync. Preserve scan order within each group.
		order, groups := r.groupedFindings()
		r.Findings = r.Findings[:0]
		for _, area := range append([]string{"journal", "checkpoint", "portage", "vdb", "storage"}, order...) {
			r.Findings = append(r.Findings, groups[area]...)
			delete(groups, area)
		}
		r.Next = r.Findings[0].Next
	}
	return r, nil
}

func (r healthReport) text(detail bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "System health  |  %s  |  %s\n", reportCount(r.Records, "installed record"), reportCount(len(r.Findings), "finding"))
	order, groups := r.groupedFindings()
	if len(groups["journal"])+len(groups["checkpoint"]) > 0 {
		out.WriteString("Let any running package operation finish before attempting recovery.\n")
	}
	if r.Next != "" {
		fmt.Fprintf(&out, "Start with %s\n", reportText(r.Next))
	} else {
		out.WriteString("No problems found by these checks. Installed programs were not run.\n")
	}
	if !r.DependenciesChecked {
		out.WriteString("Dependency checks were skipped because the installed database is incomplete.\n")
	}
	if r.WorkFree != nil {
		fmt.Fprintf(&out, "Build space  %s free", humansize.Bytes(*r.WorkFree))
		if r.SerialOnly {
			out.WriteString("  |  one build at a time")
		}
		out.WriteByte('\n')
	}
	for _, area := range order {
		writeRescueGroup(&out, area, groups[area], detail)
	}
	if !detail && len(order) < len(r.Findings) {
		out.WriteString("\nShowing one example per group. Run arise --verbose doctor health for all findings.\n")
	}
	return out.String()
}

func healthPath(tree *os.Root, path string) (string, error) {
	rel, err := filepath.Rel(tree.Name(), path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("path outside the inspected root")
	}
	return rel, nil
}

// A corrupt checkpoint or a FIFO on a mounted disk must not hang diagnosis.
func healthFile(tree *os.Root, name string) (*os.File, error) {
	f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || info.Size() > 16<<20) {
		err = errors.New("expected a regular file of at most 16 MiB")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (r *healthReport) inspectCheckpoint(tree *os.Root, p healthPaths) {
	const check = "arise maintain resume --check"
	name, err := healthPath(tree, p.resume)
	if err == nil {
		var file *os.File
		file, err = healthFile(tree, name)
		if os.IsNotExist(err) {
			return
		}
		if err == nil {
			defer file.Close()
			var pending int
			pending, err = resolve.InspectResume(io.LimitReader(file, 16<<20))
			if err == nil {
				message := reportCount(pending, "package") + " remaining. Preserve the checkpoint until the operation is accounted for."
				r.Findings = append(r.Findings, rescueFinding{"checkpoint", p.resume, message, check})
				return
			}
		}
	}
	next := check
	if errors.Is(err, resolve.ErrResumeFinalizing) {
		next = "arise recover status"
	}
	r.Findings = append(r.Findings, rescueFinding{"checkpoint", p.resume, "Cannot confirm saved progress. " + err.Error(), next})
}

// Health needs journal headers only. Full undo entries are read on demand
// by recover status. Never interpret a committed journal as pending work.
func (r *healthReport) inspectJournals(tree *os.Root, p healthPaths) {
	const next = "arise recover status"
	base, err := healthPath(tree, p.journals)
	var dirs []fs.DirEntry
	if err == nil {
		var dir *os.File
		dir, err = tree.OpenFile(base, os.O_RDONLY|syscall.O_DIRECTORY, 0)
		if err == nil {
			dirs, err = dir.ReadDir(-1)
			dir.Close()
			slices.SortFunc(dirs, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.Findings = append(r.Findings, rescueFinding{"journal", p.journals, err.Error(), next})
		return
	}
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		message, err := journalHealth(tree, filepath.Join(base, dir.Name(), "state.json"))
		if err != nil {
			message = "Cannot confirm journal status. " + err.Error()
		}
		if message != "" {
			r.Findings = append(r.Findings, rescueFinding{"journal", dir.Name(), message, next})
		}
	}
}

func journalHealth(tree *os.Root, name string) (string, error) {
	f, err := healthFile(tree, name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var h struct {
		Version int
		Root    string
		Status  string
		Live    bool `json:"live_root"`
	}
	d := json.NewDecoder(io.LimitReader(f, 16<<20))
	if err := d.Decode(&h); err != nil {
		return "", err
	}
	if d.Decode(new(any)) != io.EOF || h.Version < 1 || h.Version > journal.Version || !filepath.IsAbs(h.Root) || (filepath.Clean(h.Root) == "/") != h.Live {
		return "", errors.New("invalid journal header")
	}
	switch h.Status {
	case "committed", "rolled-back":
		return "", nil
	case "active":
		return "An operation was started without a recorded finish. Check whether it is still running.", nil
	default:
		return "", errors.New("unknown journal state")
	}
}

func (r *healthReport) inspectConfig(ctx context.Context, tree *os.Root) {
	const next = "arise --pretend dispatch-conf"
	err := fs.WalkDir(tree.FS(), "etc", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.IsDir() && strings.HasPrefix(d.Name(), "._cfg") && configUpdateTarget(path) != "" {
			r.Findings = append(r.Findings, rescueFinding{"config", "/" + path, "Review the pending configuration alongside your local settings.", next})
		}
		return nil
	})
	if err != nil {
		r.Findings = append(r.Findings, rescueFinding{"config", "/etc", "Could not inspect configuration updates. " + err.Error(), next})
	}
}

func (r *healthReport) inspectWork(tree *os.Root, p healthPaths) {
	const next = "arise doctor storage"
	free, err := healthFreeSpace(tree, p.work)
	if err != nil {
		r.Findings = append(r.Findings, rescueFinding{"storage", p.work, err.Error(), next})
		return
	}
	r.WorkFree = &free
	one, two := executor.BuildSpaceThresholds(p.reserve)
	if free == 0 || free < one {
		r.Findings = append(r.Findings, rescueFinding{"storage", p.work, "Free space is too low for a single build.", next})
	} else {
		r.SerialOnly = free < two
	}
}

func healthFreeSpace(tree *os.Root, path string) (uint64, error) {
	name, err := healthPath(tree, path)
	if err != nil {
		return 0, err
	}
	for {
		f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY, 0)
		if os.IsNotExist(err) && name != "." {
			name = filepath.Dir(name)
			continue
		}
		if err != nil {
			return 0, err
		}
		defer f.Close()
		var stat syscall.Statfs_t
		if err := syscall.Fstatfs(int(f.Fd()), &stat); err != nil {
			return 0, err
		}
		return stat.Bavail * uint64(stat.Bsize), nil
	}
}
