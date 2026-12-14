package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/airencracken/arise/internal/launchers"
	"github.com/airencracken/arise/internal/oplock"
)

func rescueLaunchers(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("rescue launchers", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("from-root", "", "trusted backup root")
	fix := flags.Bool("fix", false, "restore missing launchers")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *source != "" && !filepath.IsAbs(*source) {
		return fmt.Errorf("expected rescue launchers [--from-root /path/to/backup] [--fix]")
	}
	write := *fix && !*pretend
	if *approvePlan != "" || *savePlan != "" || write != (*approvePlanSHA256 != "") {
		return fmt.Errorf("preview with rescue launchers, then use --approve-plan-sha256 DIGEST rescue launchers --fix with the same backup")
	}
	root := commandRootPath("/")
	if !filepath.IsAbs(root) || filepath.Clean(*vdbDir) != filepath.Join(root, "var/db/pkg") {
		return fmt.Errorf("launcher repair requires an absolute ROOT and its own installed database")
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	// The VDB lock uses a sibling file. Do not create it through a link
	// into a different mounted system.
	for _, path := range []string{"var", "var/db", "var/db/pkg"} {
		info, err := tree.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("expected a physical directory at /%s", path)
		}
	}
	if write {
		lock, err := oplock.TryAcquireVDB(*vdbDir)
		if err != nil {
			return err
		}
		defer lock.Release()
		if err := checkRescueQueues(root); err != nil {
			return err
		}
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return err
	}
	var p launchers.Plan
	if write {
		p, err = launchers.Restore(ctx, tree, *source, pkgs, *approvePlanSHA256)
		if err != nil {
			return fmt.Errorf("restored %d of %d launcher paths. Run arise doctor rescue and preview again. %w", p.Restored, len(p.Actions), err)
		}
	} else {
		p, err = launchers.Build(tree, *source, pkgs)
		if err != nil {
			return err
		}
	}
	if *jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(p); err != nil {
			return err
		}
	} else {
		printLauncherPlan(os.Stdout, p)
	}
	if len(p.Blocked) > 0 {
		return fmt.Errorf("launcher repair blocked. No files changed")
	}
	return nil
}

func printLauncherPlan(w io.Writer, p launchers.Plan) {
	if p.Restored > 0 {
		fmt.Fprintf(w, "Restored and checked %d launcher paths. Run arise doctor rescue again.\n", p.Restored)
		return
	}
	fmt.Fprintf(w, "Python and Portage launchers  |  %d missing paths ready  |  %d blocked\n", len(p.Actions), len(p.Blocked))
	if p.Source != "" {
		fmt.Fprintf(w, "  Backup  %q\n", p.Source)
	}
	for _, a := range p.Actions {
		fmt.Fprintf(w, "  %s  %s\n", reportText(a.Package), a.Path)
		if a.Target != "" {
			fmt.Fprintf(w, "    Link to %s\n", a.Target)
		} else {
			fmt.Fprintf(w, "    SHA-256  %s\n", a.SHA256)
		}
	}
	for _, msg := range p.Blocked {
		fmt.Fprintln(w, "  "+reportText(msg))
	}
	if len(p.Blocked) > 0 {
		fmt.Fprintln(w, "Without a matching backup, try arise rescue bootstrap for temporary entry points.")
	}
	if p.Digest != "" {
		fmt.Fprintln(w, "Review the paths and verify the backup source before restoring. No files changed.")
		fmt.Fprintf(w, "Use --approve-plan-sha256 %s before rescue launchers and add --fix.\n", p.Digest)
	}
}
