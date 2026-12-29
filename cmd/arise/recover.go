package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/recoveryset"
)

var recoveryKeep = newPreference("recovery.keep", "3", cleanKeep.validate)

// Require an explicit count or the word "configured" on destructive runs.
func recoveryRetention(value string) (int, error) {
	if value == "configured" {
		prefs, err := loadPreferences(recoveryKeep)
		if err != nil {
			return 0, err
		}
		value = prefs[0].Value
	}
	if err := recoveryKeep.validate(value); err != nil {
		return 0, fmt.Errorf("expected a nonnegative verified set count or configured")
	}
	return strconv.Atoi(value)
}

func runRecover(args []string) {
	if len(args) == 2 && (args[0] == "pin-set" || args[0] == "unpin-set") {
		pin := args[0] == "pin-set"
		if err := recoveryset.SetPinned(filepath.Join(*binpkgDir, ".arise-recovery"), args[1], pin, *pretend); err != nil {
			fmt.Fprintf(os.Stderr, "recover: %s: %v\n", args[0], err)
			os.Exit(1)
		}
		if *jsonOutput {
			mustEmitResults("recover", args[0], []resultFields{{"preview": true, "set_id": args[1], "pinned": pin}})
			return
		}
		state := "protected from pruning"
		if !pin {
			state = "subject to normal retention"
		}
		verb := "is"
		if *pretend {
			verb = "would be"
		}
		fmt.Printf("Recovery set %q %s %s.\n", args[1], verb, state)
		return
	}
	if len(args) == 2 && args[0] == "verify-set" {
		bootID, err := recoveryset.CurrentBootID()
		if err == nil && *pretend {
			err = recoveryset.CheckAfterReboot(args[1], bootID)
			if err == nil {
				if *jsonOutput {
					mustEmitResults("recover", "verify-set", []resultFields{{"path": args[1], "preview": true}})
					return
				}
				fmt.Printf("Would mark %s verified.\n", reportText(args[1]))
				return
			}
		} else if err == nil {
			err = recoveryset.VerifyAfterReboot(args[1], bootID)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "recover: verify set: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Verified recovery set %s after a subsequent boot.\n", reportText(args[1]))
		return
	}
	if len(args) == 2 && args[0] == "prune-sets" {
		runPruneSets(args[1])
		return
	}
	if len(args) == 2 && (args[0] == "inspect-set" || args[0] == "restore-set" || args[0] == "undo-cleanup" || args[0] == "plan-rollback") {
		root := commandEnv("ROOT", "/")
		request := recoveryset.RestoreRequest{
			UndoCleanup: args[0] == "undo-cleanup", WorldFile: *worldFile,
			SetPath: args[1], RootDir: root, VDBDir: *vdbDir, JournalDir: *journalDir,
			WorkDir:          filepath.Join(*workDir, "restore"),
			ConfigurationDir: *portageConfigRoot, RepositoryDir: *repoPath,
			ApprovedDriftSHA256: *approveRecoveryDriftSHA256,
			AllowLiveRoot:       filepath.Clean(root) == string(filepath.Separator),
		}
		if args[0] == "plan-rollback" {
			plan, err := recoveryset.PlanRollback(commandContext, request)
			if err == nil {
				err = checkRollbackRemoval(plan, *vdbDir, *worldFile)
			}
			if err == nil {
				err = writeRollbackPlan(os.Stdout, plan, *jsonOutput)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "recover: rollback preview: %v\n", err)
				os.Exit(1)
			}
			return
		}
		if args[0] == "inspect-set" || *pretend {
			plan, err := recoveryset.InspectRestore(request)
			if err != nil {
				fmt.Fprintf(os.Stderr, "recover: inspect set: %v\n", err)
				os.Exit(1)
			}
			if *jsonOutput {
				if err := json.NewEncoder(os.Stdout).Encode(plan); err != nil {
					fmt.Fprintf(os.Stderr, "recover: encode restore plan: %v\n", err)
					os.Exit(1)
				}
				return
			}
			fmt.Printf("Restore preview  |  %s  |  No changes made\n", reportText(plan.SetID))
			fmt.Printf("Restore %s in reverse capture order\n", reportCount(len(plan.Artifacts), "saved package"))
			for _, artifact := range plan.Artifacts {
				fmt.Printf("  %s\n", reportText(artifact.Identity))
			}
			if plan.Cleanup != nil {
				for _, entry := range plan.Cleanup.Entries {
					fmt.Printf("  Ensure selected in world  %s\n", reportText(entry))
				}
			} else {
				fmt.Println("Restoring these packages leaves new installations in place.")
			}
			for _, drift := range plan.Drift {
				fmt.Printf("Changed since capture  %s\n", reportText(drift))
			}
			if plan.DriftApprovalSHA256 != "" {
				fmt.Printf("Review these differences before approving the restore.\nDrift approval SHA-256: %s\n", reportText(plan.DriftApprovalSHA256))
			}
			return
		}
		_, protect, mask, code := configProtectionPolicy()
		if code != 0 {
			os.Exit(code)
		}
		request.ConfigProtect, request.ConfigProtectMask = protect, mask
		if err := recoveryset.Restore(commandContext, request); err != nil {
			fmt.Fprintf(os.Stderr, "recover: restore set: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Restored recovery set %s. After reboot, check the system before marking the set verified with arise recover verify-set.\n", reportText(args[1]))
		return
	}
	if len(args) == 0 || args[0] == "status" {
		var err error
		if *jsonOutput {
			var summaries []journal.Summary
			summaries, err = journal.List(*journalDir)
			if err == nil {
				err = json.NewEncoder(os.Stdout).Encode(summaries)
			}
		} else {
			err = writeRecoveryStatus(os.Stdout, *journalDir, *vdbDir, *verbose)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "recover: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if args[0] != "rollback" || len(args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: arise recover status | arise recover rollback <journal-id> | arise recover rollback --all-active | arise recover inspect-set <path> | arise recover plan-rollback <path> | arise recover restore-set <path> | arise recover undo-cleanup <path> | arise recover verify-set <path> | arise recover pin-set ID | arise recover unpin-set ID | arise recover prune-sets <keep|configured>")
		os.Exit(2)
	}
	if err := recoverJournals(args[1], *pretend); err != nil {
		fmt.Fprintf(os.Stderr, "recover: %v\n", err)
		os.Exit(1)
	}
}

func recoverJournals(id string, preview bool) error {
	if !preview {
		lock, err := oplock.TryAcquireVDB(*vdbDir)
		if err != nil {
			return fmt.Errorf("acquire VDB lock: %w", err)
		}
		defer lock.Release()
	}
	root := filepath.Clean(commandEnv("ROOT", "/"))
	selected, err := journal.ActiveForRoot(*journalDir, id, root)
	if err != nil {
		return err
	}
	if preview && *jsonOutput {
		var rows []resultFields
		for _, op := range selected {
			summary := op.Summary()
			rows = append(rows, resultFields{"id": summary.ID, "entries": summary.Entries, "root": root, "preview": true})
		}
		mustEmitResults("recover", "rollback", rows)
		return nil
	}
	for _, op := range selected {
		operation := op.Summary()
		if preview {
			fmt.Printf("Would roll back %s under %s. No files changed.\n", reportText(operation.ID), reportText(root))
			writeJournalContext(os.Stdout, describeJournal(op, *vdbDir, *verbose), *verbose)
			continue
		}
		if err := op.Rollback(); err != nil {
			return err
		}
		summary := op.Summary()
		fmt.Printf("Recovered %s. Rolled back %s under %s.\n", reportText(summary.ID), reportCount(summary.Entries, "recorded path"), reportText(root))
	}
	if len(selected) == 0 {
		fmt.Println("No active operation journals found.")
	}
	return nil
}

func runPruneSets(value string) {
	keep, err := recoveryRetention(value)
	if err != nil {
		fmt.Fprintln(os.Stderr, "recover:", err)
		os.Exit(2)
	}
	prune, verb := recoveryset.PruneVerified, "Pruned"
	if *pretend {
		prune, verb = recoveryset.PreviewPruneVerified, "Would prune"
	}
	result, err := prune(filepath.Join(*binpkgDir, ".arise-recovery"), keep)
	if err != nil {
		fmt.Fprintf(os.Stderr, "recover: prune sets: %v\n", err)
		os.Exit(1)
	}
	if *jsonOutput {
		mustEmitResults("recover", "prune-sets", []resultFields{{"preview": true, "keep": keep, "pinned_sets": nonNilRows(result.Pinned), "unreadable_sets": nonNilRows(result.Unreadable), "remove_sets": nonNilRows(result.Removed), "remove_objects": nonNilRows(result.RemovedObjects), "preserve_sets": nonNilRows(result.Preserved)}})
		return
	}
	fmt.Printf("%s %s and %s, keeping %s.\n", verb,
		reportCount(len(result.Removed), "verified recovery set"), reportCount(len(result.RemovedObjects), "unreferenced object"), reportCount(len(result.Preserved), "set"))
	if *pretend && len(result.Removed) > 0 {
		fmt.Println("Protect any of these backups with arise recover pin-set ID before pruning.")
		for _, id := range result.Removed {
			fmt.Printf("  Would remove %q\n", id)
		}
	}
	for _, id := range result.Pinned {
		fmt.Printf("  Pinned %q\n", id)
	}
	if len(result.Unreadable) > 0 {
		fmt.Printf("Kept %d sets with unreadable or inconsistent records. Check permissions and set metadata.\n", len(result.Unreadable))
	}
}
