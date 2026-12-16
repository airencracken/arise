package phaseproto

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runConstraintWorker(t *testing.T, r Request) ([]Event, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return runWorkerCommand(exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", bashWorker), r)
}

// PMS 7.3.4 applies before the first phase, including pretend and nofetch.
// Use a file outside the event stream to catch even a discarded hook result.
func TestPMSPhaseRequiredUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, mode := range []string{"pkg_pretend", "pkg_nofetch", "pkg_setup", "pkg_preinst", "batch", "inherited", "inactive", "malformed", "restored"} {
				t.Run(mode, func(t *testing.T) {
					phase := "pkg_setup"
					if strings.HasPrefix(mode, "pkg_") {
						phase = mode
					}
					body := "IUSE='+ssl extra'\nREQUIRED_USE='ssl'\n"
					switch mode {
					case "restored":
						phase = "src_unpack"
					case "inherited":
						body = "inherit constraint\nIUSE=extra\nREQUIRED_USE='!extra'\n"
					case "inactive":
						body = "IUSE=extra\nREQUIRED_USE='extra? ( undeclared )'\n"
					case "malformed":
						body = "IUSE=ssl\nREQUIRED_USE='^^ ( ssl'\n"
					}
					r := phaseStateRequestForEAPI(t, api, body+phase+"() { echo called >> \"$T/called\"; }")
					r.ID, r.Command, r.Phase = "check", "run_phase", phase
					r.Env = map[string]string{"USE": ""}
					if mode == "batch" {
						r.Command, r.Phase, r.Phases = "run_phases", "", []string{"pkg_setup", "src_unpack"}
					}
					if mode == "inherited" {
						r.EclassDirs = []string{r.BuildDir}
						if err := os.WriteFile(filepath.Join(r.BuildDir, "constraint.eclass"), []byte("IUSE=ssl\nREQUIRED_USE=ssl\n"), 0644); err != nil {
							t.Fatal(err)
						}
					}
					if mode == "restored" {
						r.Phase = "pkg_setup"
						r.Env["USE"] = "ssl"
						r.SaveEnvironment = filepath.Join(r.TempDir, "saved")
						if events, err := runConstraintWorker(t, r); err != nil {
							t.Fatalf("save: %v %+v", err, events)
						}
						r.EnvironmentOverlay, r.SaveEnvironment = r.SaveEnvironment, ""
						r.Phase, r.Env["USE"] = phase, ""
					}
					events, err := runConstraintWorker(t, r)
					if _, statErr := os.Stat(filepath.Join(r.TempDir, "called")); !os.IsNotExist(statErr) {
						t.Errorf("phase ran or marker inaccessible: %v", statErr)
					}
					if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
						t.Fatalf("expected constraint failure, got %v %+v", err, events)
					}
					if len(events) == 0 || events[len(events)-1].Kind != "result" || *events[len(events)-1].ExitCode == 0 {
						t.Fatalf("no failure result: %+v", events)
					}
				})
			}
			// Hold USE fixed and change only the explicit all-of wrapper.
			for _, tc := range []struct {
				name, expr string
				allowed    bool
			}{
				{"direct", "^^ ( a? ( b ) c )", true},
				{"wrapped", "^^ ( ( a? ( b ) ) c )", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					body := "IUSE='a b c'\nREQUIRED_USE='" + tc.expr + "'\npkg_pretend() { echo pretend >> \"$T/called\"; }"
					r := phaseStateRequestForEAPI(t, api, body)
					r.ID, r.Command, r.Phase = "check", "run_phase", "pkg_pretend"
					r.Env = map[string]string{"USE": "c"}
					_, err := runConstraintWorker(t, r)
					data, readErr := os.ReadFile(filepath.Join(r.TempDir, "called"))
					if tc.allowed {
						if err != nil || readErr != nil || string(data) != "pretend\n" {
							t.Fatalf("phase: %v marker: %q %v", err, data, readErr)
						}
					} else if err == nil || !strings.Contains(err.Error(), "REQUIRED_USE") || !os.IsNotExist(readErr) {
						t.Fatalf("expected rejection before pretend: %v marker: %q %v", err, data, readErr)
					}
				})
			}
			t.Run("valid", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, `IUSE="ssl +other"
REQUIRED_USE="^^ ( ssl other )
implicit !disabled"
pkg_setup() { echo setup > "$T/called"; }
src_unpack() { echo unpack >> "$T/called"; }`)
				r.ImplicitIUSE = []string{"implicit", "disabled"}
				r.Env = map[string]string{"USE": "ssl implicit"}
				r.ID, r.Command, r.Phases = "valid", "run_phases", []string{"pkg_setup", "src_unpack"}
				events, err := runConstraintWorker(t, r)
				if err != nil {
					t.Fatalf("valid USE rejected: %v %+v", err, events)
				}
				if data, err := os.ReadFile(filepath.Join(r.TempDir, "called")); err != nil || string(data) != "setup\nunpack\n" {
					t.Fatalf("calls=%q err=%v", data, err)
				}
			})
			t.Run("metadata", func(t *testing.T) {
				r := phaseStateRequestForEAPI(t, api, "IUSE=ssl\nREQUIRED_USE=ssl\npkg_setup() { die; }")
				r.ID, r.Command = "metadata", "evaluate_metadata"
				events, err := runConstraintWorker(t, r)
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range events {
					if ev.Kind == "metadata" && ev.Class == "REQUIRED_USE" && ev.Message == "ssl" {
						return
					}
				}
				t.Fatal("constraint missing from metadata")
			})
		})
	}
}

func TestWorkerUseDisconnect(t *testing.T) {
	for _, reply := range []string{"", "denied\n", "allow", "allow twice\n"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		r := phaseStateRequest(t, `IUSE=ssl
REQUIRED_USE=ssl
pkg_setup() { echo ran > "$T/called"; }`)
		cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", bashWorker)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "___ARISE_EAPI=8", "___ARISE_ID=lost", "___ARISE_COMMAND=run_phase", "___ARISE_PHASE=pkg_setup", "___ARISE_EBUILD=" + r.Ebuild, "USE=ssl", "T=" + r.TempDir, "WORKDIR=" + r.WorkDir, "S=" + r.WorkDir}
		cmd.Stdin = strings.NewReader(reply)
		output, err := cmd.CombinedOutput()
		cause := ctx.Err()
		cancel()
		if err == nil || cause != nil || !strings.Contains(string(output), `"required_use":"ssl"`) || !strings.Contains(string(output), "REQUIRED_USE check failed") {
			t.Fatalf("reply %q: %v %v %s", reply, err, cause, output)
		}
		if _, err := os.Stat(filepath.Join(r.TempDir, "called")); !os.IsNotExist(err) {
			t.Errorf("phase ran on reply %q: %v", reply, err)
		}
	}
}

func TestWorkerUseProtocol(t *testing.T) {
	for _, payload := range []string{`{"required_use":null,"iuse":"ssl"}`, `{"required_use":"!ssl"}`, `{"required_use":"ssl","iuse":"ssl"}`, `{"required_use":`} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		marker := filepath.Join(t.TempDir(), "permitted")
		// The child waits for approval even if it sent malformed data.
		// The parent must release it without authorizing anything.
		cmd := exec.CommandContext(ctx, "bash", "-c", `printf '%s\n' "$1"
if IFS= read -r reply && [[ $reply == allow ]]; then : > "$2"; fi
printf '%s\n' '{"protocol":1,"id":"check","sequence":0,"kind":"result","exit_code":0}'`, "worker", payload, marker)
		_, err := runWorkerCommand(cmd, Request{ID: "check", Command: "run_phase", Phase: "pkg_setup"})
		cause := ctx.Err()
		cancel()
		if err == nil || cause != nil || !strings.Contains(err.Error(), "REQUIRED_USE") {
			t.Errorf("%s: %v %v", payload, err, cause)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("allowed %s: %v", payload, err)
		}
	}
}
