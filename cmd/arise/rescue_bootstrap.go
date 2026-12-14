package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/airencracken/arise/internal/launchers"
	"github.com/airencracken/arise/internal/vdb"
)

func rescueBootstrap(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("rescue bootstrap", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	create := fs.Bool("create", false, "create temporary entry points")
	slot := fs.String("python", "", "Python minor")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" {
		return fmt.Errorf("expected rescue bootstrap [--python 3.X] [--create]")
	}
	write := *create && !*pretend
	if write && !localRescueRoot() {
		return fmt.Errorf("create temporary launchers inside the target system or its prepared chroot")
	}
	// No dependency resolution here. Unrelated malformed dependency text
	// must not prevent a local administrator from starting Portage.
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, true)
	if err != nil {
		return err
	}
	if len(issues) > 0 {
		return fmt.Errorf("incomplete inventory at %s. Check arise doctor vdb", issues[0].Path)
	}
	var b launchers.Bootstrap
	if write {
		b, err = launchers.CreateBootstrap(ctx, pkgs, *slot)
	} else {
		tree, openErr := os.OpenRoot(commandRootPath("/"))
		if openErr != nil {
			return openErr
		}
		defer tree.Close()
		b, err = launchers.ProbeBootstrap(tree, pkgs, *slot)
	}
	if err != nil {
		return err
	}
	if *jsonOutput {
		return json.NewEncoder(os.Stdout).Encode(b)
	}
	fmt.Printf("Python %s  |  %s\n", b.Python, reportText(b.Portage))
	if b.Library != "" {
		fmt.Printf("  Temporary interpreter requires /usr/bin/cc and %s\n", b.Library)
	} else {
		fmt.Printf("  Use %s directly, bypassing python-exec\n", b.Interpreter)
	}
	if !write {
		fmt.Printf("No files changed. On a trusted system run arise rescue bootstrap --create --python %s\n", b.Python)
		return nil
	}
	fmt.Printf("Temporary entry points in %s. Test them before use.\n  %s/python3 -I -B -c 'import portage'\n  %s/emerge --version\n", b.Directory, b.Directory, b.Directory)
	fmt.Println("Package files are unchanged. Repair the installed launchers before upgrading. Remove the temporary directory after recovery.")
	return nil
}
