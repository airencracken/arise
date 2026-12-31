package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/eprefix"
	"github.com/airencracken/arise/internal/launchers"
	"github.com/airencracken/arise/internal/oplock"
)

// This lane never invokes the source repair resolver, a target executable,
// or a hook. --from-root names the mount point, just like ROOT.
func prefixRepair(ctx context.Context, args []string) (launchers.Plan, error) {
	var empty launchers.Plan
	root, prefix := commandRootPath("/"), targetPrefix()
	if root == "/" || prefix == "" || len(args) == 0 || (args[0] != "plan" && args[0] != "apply") {
		return empty, errors.New("use rescue plan or apply with a mounted Gentoo Prefix")
	}
	flags := flag.NewFlagSet("prefix repair", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("from-root", "", "trusted backup root")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 || (*source != "" && !filepath.IsAbs(*source)) {
		return empty, errors.New("expected rescue plan or apply [--from-root /trusted/backup]")
	}
	write := args[0] == "apply" && !*pretend
	if *approvePlan != "" || *savePlan != "" || write != (*approvePlanSHA256 != "") {
		return empty, errors.New("preview with rescue plan, then use --approve-plan-sha256 DIGEST rescue apply with the same backup")
	}
	if *vdbDir != commandStatePath("/var/db/pkg") {
		return empty, errors.New("Prefix repairs require the selected installation's own database")
	}
	if err := eprefix.CheckDatabase(root, prefix, *vdbDir); err != nil {
		return empty, err
	}
	eroot := commandStatePath("/")
	if *journalDir != filepath.Join(eroot, "var/tmp/arise/journal") {
		return empty, errors.New("Prefix rescue requires the target's default journal directory")
	}
	if err := eprefix.CheckDirectories(eroot, "var/tmp/arise/journal", "var/cache/edb"); err != nil {
		return empty, err
	}
	donor := ""
	if *source != "" {
		donor = filepath.Join(*source, prefix)
		if err := eprefix.CheckDirectories("/", strings.TrimPrefix(donor, "/")); err != nil {
			return empty, fmt.Errorf("backup: %w", err)
		}
	}
	tree, err := os.OpenRoot(eroot)
	if err != nil {
		return empty, err
	}
	defer tree.Close()
	if issue := rescueDatabaseIssue(tree, eroot, *vdbDir); issue != "" {
		return empty, errors.New(issue)
	}
	if write {
		lock, err := oplock.TryAcquireVDB(*vdbDir)
		if err != nil {
			return empty, err
		}
		defer lock.Release()
	}
	if err := checkRescueQueues(eroot); err != nil {
		return empty, err
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return empty, err
	}
	for i := range pkgs {
		pkg := &pkgs[i]
		if err := eprefix.CheckRecord(root, prefix, filepath.Join(*vdbDir, pkg.CPV())); err != nil {
			return empty, err
		}
		pkg.Contents, err = contents.InPrefix(pkg.Contents, prefix)
		if err != nil {
			return empty, fmt.Errorf("%s: %w", pkg.CPV(), err)
		}
	}
	return launchers.Prefix(ctx, tree, donor, pkgs, *approvePlanSHA256)
}

func prefixRepairText(p launchers.Plan) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Mounted Prefix %q\nPython and Portage launchers and essential tools only. Paths are relative to this Prefix.\n", p.Root)
	if p.Source != "" {
		fmt.Fprintf(&out, "Backup Prefix %q\n", p.Source)
	}
	for _, a := range p.Actions {
		fmt.Fprintf(&out, "  %s  %q", reportText(a.Package), a.Path)
		if a.Target != "" {
			fmt.Fprintf(&out, " -> %q\n", a.Target)
		} else {
			fmt.Fprintf(&out, "  SHA256 %s\n", a.SHA256)
		}
	}
	for _, b := range p.Blocked {
		fmt.Fprintln(&out, "Blocked  "+reportText(b))
	}
	switch {
	case p.Restored > 0:
		fmt.Fprintf(&out, "Restored and verified %d paths. Run arise doctor rescue again.\n", p.Restored)
	case len(p.Blocked) > 0:
		fmt.Fprintln(&out, "No files changed. Review the findings and verify the backup before retrying.")
	case p.Digest != "":
		fmt.Fprintf(&out, "No files changed. Keep ROOT and EPREFIX set. After review, run\n  arise --approve-plan-sha256 %s rescue apply", p.Digest)
		if p.Source != "" {
			source := strings.TrimSuffix(p.Source, targetPrefix())
			if source == "" {
				source = "/"
			}
			if reportText(source) != source {
				out.WriteString(" --from-root BACKUP  # supply the original backup path")
			} else {
				fmt.Fprintf(&out, " --from-root '%s'", strings.ReplaceAll(source, "'", "'\\''"))
			}
		}
		out.WriteByte('\n')
	default:
		fmt.Fprintln(&out, "No missing supported paths. Run arise doctor rescue for broader checks.")
	}
	return out.String()
}

func runPrefixRepair(ctx context.Context, args []string) int {
	p, err := prefixRepair(ctx, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "rescue: %v\n", err)
		if p.Restored > 0 {
			fmt.Fprintf(os.Stderr, "%d paths restored. Run rescue plan again before retrying.\n", p.Restored)
		}
		return 1
	}
	if *jsonOutput {
		err = json.NewEncoder(os.Stdout).Encode(p)
	} else {
		_, err = fmt.Print(prefixRepairText(p))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(p.Blocked) > 0 {
		return 1
	}
	return 0
}
