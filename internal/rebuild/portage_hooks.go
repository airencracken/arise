package rebuild

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/phaseproto"
)

// Portage stores the Bash declarations directly in its environment.
// Read only simple identity declarations and function names at preflight.
// Never source the environment or the stored ebuild to plan a transaction.
func verifyPortageHooks(metadata map[string]string, state []byte) error {
	if len(state) == 0 || bytes.IndexByte(state, 0) >= 0 || bytes.Contains(state, []byte("# ARISE_PHASE_STATE_")) {
		return fmt.Errorf("invalid Portage binary environment or missing Arise ABI")
	}
	if err := checkPortageDeclarations(metadata, state); err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, name := range strings.Fields(metadata["DEFINED_PHASES"]) {
		phase := ebuild.PhaseFunction(name)
		if phase == "" || declared[phase] {
			return fmt.Errorf("invalid binary DEFINED_PHASES entry %q", name)
		}
		declared[phase] = true
	}
	counts := lifecycleFunctionCounts(state)
	for _, name := range binaryHookNames {
		if counts[name] > 1 || declared[name] != (counts[name] == 1) {
			return fmt.Errorf("Portage environment %s does not match DEFINED_PHASES", name)
		}
	}
	return nil
}

func checkPortageDeclarations(metadata map[string]string, state []byte) error {
	expected := []string{"CATEGORY", "PF", "EAPI", "SLOT", "USE"}
	seen := map[string]bool{}
	for line := range bytes.Lines(state) {
		if !bytes.HasPrefix(line, []byte("declare -")) {
			continue
		}
		field, raw, ok := strings.Cut(strings.TrimSuffix(string(line), "\n"), "=")
		if !ok {
			continue
		}
		_, name, _ := strings.Cut(strings.TrimPrefix(field, "declare "), " ")
		if !slices.Contains(expected, name) {
			continue
		}
		if seen[name] || len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
			return fmt.Errorf("invalid saved binary %s declaration", name)
		}
		seen[name] = true
		value, want := raw[1:len(raw)-1], metadata[name]
		if name == "USE" {
			a, b := strings.Fields(value), strings.Fields(want)
			slices.Sort(a)
			slices.Sort(b)
			if slices.Equal(a, b) {
				continue
			}
		}
		if value != want {
			return fmt.Errorf("saved %s differs from Portage binary metadata", name)
		}
	}
	for _, name := range expected {
		if !seen[name] {
			return fmt.Errorf("Portage binary environment omits %s", name)
		}
	}
	return nil
}

// Use the installed record for the outgoing package, never the incoming
// package's signature as evidence for the identity of the old shell.
func (old *binaryPredecessor) inspectPortage(phases string, state []byte) error {
	meta := map[string]string{
		"CATEGORY": filepath.Base(filepath.Dir(old.path)), "PF": filepath.Base(old.path),
		"EAPI": old.eapi, "DEFINED_PHASES": phases,
	}
	for _, key := range []string{"SLOT", "USE"} {
		value, err := readRemovalFile(old.path, key)
		if err != nil {
			return err
		}
		meta[key] = strings.TrimSpace(string(value))
	}
	if err := verifyPortageHooks(meta, state); err != nil {
		return fmt.Errorf("installed %s: %w", old.path, err)
	}
	for _, name := range strings.Fields(phases) {
		if phase := ebuild.PhaseFunction(name); phase == "pkg_prerm" || phase == "pkg_postrm" {
			source, err := readRemovalFile(old.path, meta["PF"]+".ebuild")
			if err != nil {
				return err
			}
			if ebuild.HeaderEAPI(string(source)) != old.eapi {
				return fmt.Errorf("installed %s EAPI mismatch", old.path)
			}
			old.snapshot, old.portagePhases = state, phases
			break
		}
	}
	return nil
}

// Run discovery only inside the install boundary on the verified snapshot.
// Capture the actual shell function table, including hooks used only on a
// later removal. The first real phase consumes the worker's saved state.
func (l *InstalledLifecycle) importPortageHooks(ctx context.Context, declared string) error {
	r := installedLifecycleDiscoveryRequest(l.request)
	r.ID, r.Command, r.Phase = "import-binary", "discover_phases", ""
	r.SaveEnvironment = filepath.Join(l.workDir, "imported.environment")
	if _, err := runPhaseWorker(ctx, r, l.cfg, phaseproto.WorkerOptions{Isolation: phaseproto.IsolationPortage, DurableLog: l.log}); err != nil {
		return fmt.Errorf("import Portage binary environment: %w", err)
	}
	state, err := readRemovalFile(l.workDir, filepath.Base(r.SaveEnvironment))
	if err != nil {
		return err
	}
	header, phases, err := phaseproto.ParseSavedEnvironmentHeader(state)
	if err != nil || header == nil {
		return fmt.Errorf("worker did not save a complete Portage binary environment")
	}
	if err := verifyBinaryPhaseTable(declared, phases); err != nil {
		return err
	}
	l.request.EnvironmentOverlay = r.SaveEnvironment
	l.phases, l.environmentPhases = phases, phases
	l.prepareRecipe = nil
	return nil
}
