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
	return rescuePrograms(ctx, "launchers", args)
}

func rescuePrograms(ctx context.Context, command string, args []string) error {
	tools := command == "tools"
	flags := flag.NewFlagSet("rescue "+command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	source := flags.String("from-root", "", "trusted backup root")
	fix := flags.Bool("fix", false, "restore missing launchers")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if (!tools && flags.NArg() != 0) || (*source != "" && !filepath.IsAbs(*source)) {
		if tools {
			return fmt.Errorf("expected rescue tools [--from-root DIR] [--fix] [NAME ...]")
		}
		return fmt.Errorf("expected rescue launchers [--from-root /path/to/backup] [--fix]")
	}
	write := *fix && !*pretend
	if *approvePlan != "" || *savePlan != "" || write != (*approvePlanSHA256 != "") {
		return fmt.Errorf("preview with rescue %s, then use --approve-plan-sha256 DIGEST rescue %s --fix with the same options", command, command)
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
	if tools {
		p, err = launchers.Tools(ctx, tree, *source, pkgs, flags.Args(), *approvePlanSHA256)
		if err != nil {
			return fmt.Errorf("rescue tools (%d paths restored): %w", p.Restored, err)
		}
	} else if write {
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
		return fmt.Errorf("%s repair blocked. No files changed", command)
	}
	return nil
}

func printLauncherPlan(w io.Writer, p launchers.Plan) {
	title, command := "Python and Portage launchers", "launchers"
	if p.Operation == "rescue-tools" {
		title, command = "Essential build tools", "tools"
	}
	if p.Restored > 0 {
		fmt.Fprintf(w, "Restored and checked %d paths. Run arise doctor rescue again.\n", p.Restored)
		return
	}
	fmt.Fprintf(w, "%s  |  %d missing paths ready  |  %d blocked\n", title, len(p.Actions), len(p.Blocked))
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
	if command == "launchers" && len(p.Blocked) > 0 {
		fmt.Fprintln(w, "Without a matching backup, try arise rescue bootstrap for temporary entry points.")
	}
	if command == "tools" && len(p.Blocked) > 0 {
		fmt.Fprintln(w, "Use a trusted matching stage3 or backup. Select tool names to review a smaller repair.")
	}
	if p.Digest != "" {
		fmt.Fprintln(w, "Review the paths and verify the backup source before restoring. No files changed.")
		fmt.Fprintf(w, "Use --approve-plan-sha256 %s before rescue %s and add --fix.\n", p.Digest, command)
	}
}
