// Package phaseproto defines the versioned, line-delimited JSON contract
// between Arise's Go control plane and an isolated Bash ebuild worker.
package phaseproto

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/distfiles"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/imagepolicy"
	"github.com/airencracken/gentooling"
	"golang.org/x/sys/unix"
)

const Version = 1

// SavedEnvironmentMarker identifies complete phase state, including functions
// intentionally removed during the build. Older snapshots need legacy fallback.
const SavedEnvironmentMarker = "# ARISE_PHASE_STATE_V3"

// HasCompleteSavedEnvironment also accepts the previous complete snapshot
// format, whose helper state used names outside the reserved PM namespace.
func HasCompleteSavedEnvironment(state []byte) bool {
	if bytes.HasPrefix(state, []byte(SavedEnvironmentMarker+"\n")) {
		_, _, err := ParseSavedEnvironmentHeader(state)
		return err == nil
	}
	const legacy = "# ARISE_PHASE_STATE_V2\n"
	return bytes.HasPrefix(state, []byte(legacy)) || bytes.Contains(state, []byte("\n"+legacy))
}

type IsolationMode string

const (
	IsolationPortage    IsolationMode = "portage"
	IsolationBubblewrap IsolationMode = "bubblewrap"
)

type WorkerOptions struct {
	Console     *ConfigConsole
	Isolation   IsolationMode
	Namespaces  NamespaceOptions
	Diagnostics io.Writer
	DurableLog  *PackageLog
	FinalizeLog bool
	CompressLog bool
	OnEvent     func(Event)
	OnUsage     func(buildusage.Cost)
}

// NamespaceOptions mirrors the independent namespace controls used by
// Portage. User namespaces are intentionally absent: the recovery-compatible
// backend must work when unprivileged user namespaces are disabled.
type NamespaceOptions struct {
	Network bool
	IPC     bool
	Mount   bool
	PID     bool
}

type namespaceSpec struct {
	name      string
	requested bool
	arguments []string
}

var safeToken = regexp.MustCompile(`^[A-Za-z0-9_.:+-]+$`)
var safePackageIdentity = regexp.MustCompile(`^[A-Za-z0-9_.:+/-]+$`)

type Request struct {
	// Host paths for the parent-side metadata check. Never sent to the worker.
	repositoryRoots   []string
	profileShellNames []string
	// Internal worker settings. Never import them from external requests.
	RequireDefaultSetup bool     `json:"-"`
	RequiredHooks       []string `json:"-"`

	ImplicitIUSE         []string               `json:"-"`
	CompilerFIFO         string                 `json:"-"`
	Protocol             int                    `json:"protocol"`
	ID                   string                 `json:"id"`
	Command              string                 `json:"command"`
	Phase                string                 `json:"phase"`
	Phases               []string               `json:"phases,omitempty"`
	EAPI                 string                 `json:"eapi"`
	Ebuild               string                 `json:"ebuild"`
	Environment          string                 `json:"environment,omitempty"`         // decompressed installed VDB environment
	EnvironmentOverlay   string                 `json:"environment_overlay,omitempty"` // saved state from a preceding phase
	SaveEnvironment      string                 `json:"save_environment,omitempty"`    // atomic output for the next phase
	Env                  map[string]string      `json:"env"`
	EclassDirs           []string               `json:"eclass_dirs,omitempty"`
	UserPatchDirs        []string               `json:"user_patch_dirs,omitempty"`
	InstallQAChecks      []string               `json:"install_qa_checks,omitempty"`
	WorkDir              string                 `json:"work_dir,omitempty"`
	BuildDir             string                 `json:"build_dir,omitempty"`
	ConfigRoot           string                 `json:"config_root,omitempty"`
	SourceDir            string                 `json:"source_dir,omitempty"`
	ImageDir             string                 `json:"image_dir,omitempty"`
	EPrefix              string                 `json:"eprefix,omitempty"`
	RootDir              string                 `json:"root_dir,omitempty"`
	SysrootDir           string                 `json:"sysroot_dir,omitempty"`
	BrootDir             string                 `json:"broot_dir,omitempty"`
	TempDir              string                 `json:"temp_dir,omitempty"`
	HomeDir              string                 `json:"home_dir,omitempty"`
	LogFile              string                 `json:"log_file,omitempty"`
	Package              PackageIdentity        `json:"package,omitempty"`
	Policy               ExecutionPolicy        `json:"policy,omitempty"`
	Distfiles            *distfiles.VerifiedSet `json:"-"`
	HasVersion           map[string]bool        `json:"-"`
	BestVersion          map[string]string      `json:"-"` // domain + tab + atom -> installed CPV
	QueryHelper          string                 `json:"-"` // constrained Arise subprocess, never an ebuild-selected command
	QueryRootVDB         string                 `json:"-"`
	QuerySysrootVDB      string                 `json:"-"`
	QueryBrootVDB        string                 `json:"-"`
	SourceMetadataSHA256 string                 `json:"source_metadata_sha256,omitempty"`
	EmitMetadata         bool                   `json:"emit_metadata,omitempty"`
}

// PackageIdentity contains the PMS package variables owned by the execution
// protocol. Keeping them typed prevents package.env from changing the identity
// of the ebuild selected by the resolver.
type PackageIdentity struct {
	Category   string `json:"category"`
	PN         string `json:"pn"`
	PV         string `json:"pv"`
	PR         string `json:"pr"`
	P          string `json:"p"`
	PVR        string `json:"pvr"`
	PF         string `json:"pf"`
	Slot       string `json:"slot"`
	Repository string `json:"repository"`
}

type Event struct {
	Protocol int    `json:"protocol"`
	ID       string `json:"id"`
	Sequence uint64 `json:"sequence"`
	Kind     string `json:"kind"` // phase, log, qa, result
	Stream   string `json:"stream,omitempty"`
	Class    string `json:"class,omitempty"` // elog class, metadata key or terminal failure classification
	Message  string `json:"message,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func (r Request) Validate() error {
	if r.Protocol != Version {
		return fmt.Errorf("phase protocol: unsupported request version %d", r.Protocol)
	}
	if r.ID == "" || r.EAPI == "" || r.Ebuild == "" {
		return fmt.Errorf("phase protocol: incomplete request")
	}
	for _, validate := range []func() error{r.validateCommand, r.validateTokens, r.validatePaths, r.validatePackageIdentity, r.validateLifecycle} {
		if err := validate(); err != nil {
			return err
		}
	}
	if r.QueryHelper != "" && (r.QueryRootVDB == "" || r.QueryBrootVDB == "") {
		return fmt.Errorf("phase protocol: runtime query helper requires both VDB paths")
	}
	if len(r.UserPatchDirs) != 0 && r.WorkDir == "" {
		return fmt.Errorf("phase protocol: user patches require a work directory")
	}
	return nil
}

func (r Request) validateCommand() error {
	validPhase := r.Command == "run_phase" && r.Phase != "" && len(r.Phases) == 0
	validPhases := r.Command == "run_phases" && r.Phase == "" && len(r.Phases) != 0
	validDiscovery := r.Command == "discover_phases" && r.Phase == "" && len(r.Phases) == 0
	validMetadata := r.Command == "evaluate_metadata" && r.Phase == "" && len(r.Phases) == 0
	if validPhases && len(r.Phases) > 1 {
		for _, phase := range r.Phases {
			if phase == "pkg_pretend" {
				return fmt.Errorf("phase protocol: pkg_pretend must run separately from the build sequence")
			}
		}
	}
	if validPhase || validPhases || validDiscovery || validMetadata {
		return nil
	}
	if r.Command != "run_phase" && r.Command != "run_phases" && r.Command != "discover_phases" && r.Command != "evaluate_metadata" {
		return fmt.Errorf("phase protocol: unsupported command %q", r.Command)
	}
	return fmt.Errorf("phase protocol: invalid phase for command %s", r.Command)
}

func (r Request) validateTokens() error {
	if !safeToken.MatchString(r.ID) || (r.Phase != "" && !safeToken.MatchString(r.Phase)) || !safeToken.MatchString(r.EAPI) {
		return fmt.Errorf("phase protocol: unsafe request token")
	}
	for _, phase := range r.Phases {
		if !safeToken.MatchString(phase) {
			return fmt.Errorf("phase protocol: unsafe phase token")
		}
	}
	if !eapis.Lookup(r.EAPI).Executable {
		return fmt.Errorf("phase protocol: unsupported EAPI %q (supported: 7, 8, 9)", r.EAPI)
	}
	return nil
}

type requestPath struct {
	label string
	value string
}

func requireAbsolute(paths []requestPath) error {
	for _, path := range paths {
		if path.value != "" && !filepath.IsAbs(path.value) {
			return fmt.Errorf("phase protocol: %s must be absolute", path.label)
		}
	}
	return nil
}

func (r Request) validatePaths() error {
	if _, err := NormalizePrefix(r.EPrefix); err != nil {
		return err
	}
	paths := []requestPath{
		{"ebuild path", r.Ebuild}, {"installed environment path", r.Environment},
		{"environment overlay path", r.EnvironmentOverlay}, {"saved environment path", r.SaveEnvironment},
		{"work directory", r.WorkDir}, {"build directory", r.BuildDir},
		{"configuration root directory", r.ConfigRoot}, {"source directory", r.SourceDir},
		{"image directory", r.ImageDir}, {"ROOT directory", r.RootDir},
		{"SYSROOT directory", r.SysrootDir}, {"BROOT directory", r.BrootDir},
		{"temporary directory", r.TempDir}, {"home directory", r.HomeDir},
		{"PORTAGE_LOG_FILE", r.LogFile}, {"query helper path", r.QueryHelper},
		{"runtime SYSROOT VDB path", r.QuerySysrootVDB},
		{"runtime ROOT VDB path", r.QueryRootVDB}, {"runtime BROOT VDB path", r.QueryBrootVDB},
	}
	for _, directory := range r.EclassDirs {
		paths = append(paths, requestPath{"eclass directory", directory})
	}
	for _, check := range r.InstallQAChecks {
		paths = append(paths, requestPath{"install QA check path", check})
	}
	for _, directory := range r.UserPatchDirs {
		paths = append(paths, requestPath{"user patch directory", directory})
	}
	return requireAbsolute(paths)
}

func (r Request) validateLifecycle() error {
	switch kind := r.Env["MERGE_TYPE"]; kind {
	case "", "source", "binary", "buildonly":
	default:
		return fmt.Errorf("phase protocol: invalid MERGE_TYPE %q", kind)
	}
	if version := r.Env["REPLACED_BY_VERSION"]; version != "" {
		if _, err := atom.ParseVersion(version); err != nil {
			return fmt.Errorf("phase protocol: invalid REPLACED_BY_VERSION: %w", err)
		}
	}
	versions := r.Env["REPLACING_VERSIONS"]
	if strings.TrimSpace(versions) != versions {
		return fmt.Errorf("phase protocol: leading or trailing whitespace in REPLACING_VERSIONS")
	}
	for _, version := range strings.Fields(versions) {
		if _, err := atom.ParseVersion(version); err != nil {
			return fmt.Errorf("phase protocol: invalid REPLACING_VERSIONS: %w", err)
		}
	}
	return nil
}

func (r Request) validatePackageIdentity() error {
	if r.Package == (PackageIdentity{}) {
		return nil
	}
	fields := []struct{ label, value string }{
		{"CATEGORY", r.Package.Category}, {"PN", r.Package.PN}, {"PV", r.Package.PV},
		{"PR", r.Package.PR}, {"P", r.Package.P}, {"PVR", r.Package.PVR},
		{"PF", r.Package.PF}, {"SLOT", r.Package.Slot}, {"repository", r.Package.Repository},
	}
	for _, field := range fields {
		if field.value == "" || !safePackageIdentity.MatchString(field.value) {
			return fmt.Errorf("phase protocol: unsafe or incomplete package identity %s", field.label)
		}
	}
	return nil
}

func DefaultPhases(eapi string) ([]string, error) {
	if !eapis.Lookup(eapi).Executable {
		return nil, fmt.Errorf("phase protocol: unsupported EAPI %q (supported: 7, 8, 9)", eapi)
	}
	return []string{"pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_test", "src_install", "pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm"}, nil
}

// RunBashWorker starts one clean Bash process for one phase request. The
// worker's stdout is reserved exclusively for protocol events; ebuild output
// is captured and returned as ordered log events.
func RunBashWorker(ctx context.Context, request Request) ([]Event, error) {
	return RunBashWorkerWithOptions(ctx, request, WorkerOptions{Isolation: IsolationPortage})
}

func RunBashWorkerWithOptions(ctx context.Context, request Request, options WorkerOptions) ([]Event, error) {
	if err := options.Console.validate(request, options.Isolation); err != nil {
		return nil, err
	}
	if options.DurableLog != nil {
		if request.LogFile != "" && request.LogFile != options.DurableLog.Path() {
			return nil, fmt.Errorf("phase log: request path %s does not match reserved log %s", request.LogFile, options.DurableLog.Path())
		}
		request.LogFile = options.DurableLog.Path()
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	// A caller may have selected a cached version before the file changed.
	// Check the actual source before any worker or preparation runs. A
	// saved environment replaces the ebuild and has no header of its own.
	if request.Environment == "" && request.EnvironmentOverlay == "" {
		level, err := ebuild.ReadEAPI(request.Ebuild)
		if err != nil {
			return persistWorkerEvents(request, nil, fmt.Errorf("phase protocol: read EAPI: %w", err), options)
		}
		if level != request.EAPI {
			return persistWorkerEvents(request, nil, fmt.Errorf("phase protocol: ebuild EAPI %q does not match preflight EAPI %q", level, request.EAPI), options)
		}
	}
	if err := request.preparePrefixImage(); err != nil {
		return nil, fmt.Errorf("prepare ED: %w", err)
	}
	prepared, err := prepareVerifiedDistfiles(request)
	if err != nil {
		return persistWorkerEvents(request, nil, err, options)
	}
	request = prepared
	if request.Policy.DropPrivileges {
		if err := prepareUserprivWorkspace(request); err != nil {
			return persistWorkerEvents(request, nil, fmt.Errorf("phase isolation: prepare userpriv workspace: %w", err), options)
		}
	}
	if request.Policy.Configured {
		options.Namespaces.Network = request.Policy.NetworkSandbox
		options.Namespaces.IPC = request.Policy.IPCSandbox
		options.Namespaces.PID = request.Policy.PIDSandbox
		options.Namespaces.Mount = request.Policy.MountSandbox
	}
	script, err := workerScript()
	if err != nil {
		return persistWorkerEvents(request, nil, fmt.Errorf("phase worker: prepare script: %w", err), options)
	}
	defer script.Close()
	switch options.Isolation {
	case "", IsolationPortage:
		executable := "/bin/bash"
		path := "/dev/fd/3"
		if options.Console != nil {
			path = "/dev/fd/6" // pkg_config uses descriptors 3 through 5.
		}
		arguments := []string{"--noprofile", "--norc", path}
		if !request.Policy.Configured || request.Policy.Sandbox {
			sandbox, err := exec.LookPath("sandbox")
			if err != nil {
				return persistWorkerEvents(request, nil, fmt.Errorf("phase isolation: Portage sandbox is required: %w", err), options)
			}
			executable = sandbox
			arguments = append([]string{"/bin/bash"}, arguments...)
			processName := "[" + request.Package.Category + "/" + request.Package.PF + "] sandbox"
			executable, arguments = namedExecutable(processName, executable, arguments)
		}
		if request.Policy.DropPrivileges {
			runuser, lookupErr := exec.LookPath("runuser")
			if lookupErr != nil {
				return persistWorkerEvents(request, nil, fmt.Errorf("phase isolation: userpriv requires runuser: %w", lookupErr), options)
			}
			executable, arguments = credentialCommand(runuser, "portage", executable, arguments)
		}
		requested := namespaceSpecs(options.Namespaces)
		if namespacesRequested(requested) {
			unshare, lookupErr := exec.LookPath("unshare")
			if lookupErr != nil {
				warnNamespace(options.Diagnostics, "namespace isolation unavailable: unshare executable not found; continuing with Portage sandbox")
			} else {
				enabled, warnings := selectNamespaces(requested, func(arguments []string) error {
					probeArguments := append(append([]string{}, arguments...), "--", "/bin/true")
					return exec.CommandContext(ctx, unshare, probeArguments...).Run()
				})
				for _, warning := range warnings {
					warnNamespace(options.Diagnostics, warning)
				}
				if len(enabled) != 0 {
					// Namespace isolation is the outer launcher. Prefixing unshare to
					// arguments only happened to work while executable was sandbox
					// (sandbox then executed unshare). For Portage's intentionally
					// unsandboxed lifecycle phases it produced `bash /usr/bin/unshare`,
					// causing Bash to parse the ELF binary as a script. Preserve the
					// selected inner executable explicitly in both cases.
					executable, arguments = namespaceCommand(unshare, enabled, executable, arguments)
				}
			}
		}
		command := exec.CommandContext(ctx, executable, arguments...)
		command.Dir = workerHostDirectory(request)
		var restore func() error
		if options.Console != nil {
			restore, err = options.Console.attach(command)
			if err != nil {
				return persistWorkerEvents(request, nil, err, options)
			}
		}
		command.ExtraFiles = append(command.ExtraFiles, script)
		events, runErr := runMeasuredWorker(ctx, command, request, 2*time.Second, options.OnEvent, options.OnUsage)
		if restore != nil {
			if err := restore(); err != nil {
				runErr = errors.Join(runErr, fmt.Errorf("restore terminal: %w", err))
			}
		}
		return persistWorkerEvents(request, events, runErr, options)
	case IsolationBubblewrap:
		command, isolatedRequest, err := isolatedBashCommand(ctx, request, true)
		if err != nil {
			return persistWorkerEvents(request, nil, err, options)
		}
		command.ExtraFiles = append(command.ExtraFiles, script)
		events, runErr := runMeasuredWorker(ctx, command, isolatedRequest, 2*time.Second, options.OnEvent, options.OnUsage)
		return persistWorkerEvents(request, events, runErr, options)
	default:
		return persistWorkerEvents(request, nil, fmt.Errorf("phase isolation: unknown mode %q", options.Isolation), options)
	}
}

func namespaceCommand(unshare string, enabled []string, executable string, arguments []string) (string, []string) {
	wrapped := append(append([]string{}, enabled...), "--", executable)
	wrapped = append(wrapped, arguments...)
	return unshare, wrapped
}

// workerHostDirectory prevents isolated workers from inheriting Arise's
// invocation directory. In particular, a userpriv worker cannot traverse
// root's home directory when Arise is invoked from there. WORKDIR is prepared
// for the worker before launch; metadata-only requests fall back to the
// repository directory containing the selected ebuild.
func workerHostDirectory(request Request) string {
	if request.WorkDir != "" {
		return request.WorkDir
	}
	return filepath.Dir(request.Ebuild)
}

// Portage gives sandbox workers an argv[0] such as
// "[category/package-version] sandbox". Besides making process listings useful,
// this is the long-standing interface used by genlop -c to discover active
// merges. The tiny exec wrapper survives runuser and namespace launchers while
// replacing itself immediately with the real sandbox process.
func namedExecutable(name, executable string, arguments []string) (string, []string) {
	// Do not place the literal Portage title in an outer launcher's argv.
	// genlop discovers active merges by matching " sandbox " plus the bracketed
	// package title in `ps` output.  Namespace launchers retain their complete
	// child argv and would therefore look like a second active sandbox.  Encode
	// the title until the innermost exec reconstructs argv[0].
	encodedName := strings.ReplaceAll(name, " ", `\x20`)
	wrapped := []string{"-c", `printf -v process_name '%b' "$1"; exec -a "$process_name" "$2" "${@:3}"`, "arise-exec-a", encodedName, executable}
	wrapped = append(wrapped, arguments...)
	return "/bin/bash", wrapped
}

// credentialCommand deliberately remains inside namespaceCommand. Namespace
// creation requires root, while only the ebuild phase itself runs as portage.
func credentialCommand(runuser, user, executable string, arguments []string) (string, []string) {
	// The worker receives a deliberately curated environment, including a
	// package-local HOME beneath its prepared work directory. Without
	// --preserve-environment, runuser replaces HOME with the passwd entry for
	// the portage account (normally /var/lib/portage/home), which is not
	// package-owned or necessarily writable.
	wrapped := []string{"--preserve-environment", "-u", user, "--", executable}
	wrapped = append(wrapped, arguments...)
	return runuser, wrapped
}

func prepareUserprivWorkspace(request Request) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("userpriv requires Arise to run as root")
	}
	builder, err := imagepolicy.PortageBuilder()
	if err != nil {
		return err
	}
	uid, gid := builder.UID, builder.GID
	if request.WorkDir == "" {
		return fmt.Errorf("userpriv requires a work directory")
	}
	if err := filepath.WalkDir(request.WorkDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := os.Lchown(path, uid, gid); err != nil {
			return fmt.Errorf("chown %s: %w", path, err)
		}
		return nil
	}); err != nil {
		return err
	}
	if request.LogFile != "" {
		if err := os.Chown(request.LogFile, uid, gid); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("chown package log %s: %w", request.LogFile, err)
		}
	}
	return nil
}

func persistWorkerEvents(request Request, events []Event, runErr error, options WorkerOptions) ([]Event, error) {
	if options.DurableLog == nil {
		return events, runErr
	}
	for _, event := range events {
		stream := event.Stream
		if event.Class != "" {
			stream = event.Class
		}
		message := event.Message
		if event.Kind == "result" && event.ExitCode != nil {
			message = fmt.Sprintf("exit_code=%d", *event.ExitCode)
		}
		if err := options.DurableLog.WriteRecord(event.Sequence, request.ID, request.Phase, event.Kind, stream, message); err != nil {
			return events, fmt.Errorf("%w (durable log: %s)", err, options.DurableLog.Path())
		}
	}
	if runErr != nil {
		sequence := uint64(1)
		if len(events) != 0 {
			sequence = events[len(events)-1].Sequence + 1
		}
		if err := options.DurableLog.WriteRecord(sequence, request.ID, request.Phase, "terminal-error", "stderr", runErr.Error()); err != nil {
			return events, fmt.Errorf("%v; %w (durable log: %s)", runErr, err, options.DurableLog.Path())
		}
	}
	if err := options.DurableLog.Sync(); err != nil {
		return events, fmt.Errorf("%v (durable log: %s)", err, options.DurableLog.Path())
	}
	if options.FinalizeLog {
		if err := options.DurableLog.Finalize(options.CompressLog); err != nil {
			return events, fmt.Errorf("%w (durable log: %s)", err, options.DurableLog.Path())
		}
	}
	if runErr != nil {
		return events, fmt.Errorf("%w (durable log: %s)", runErr, options.DurableLog.Path())
	}
	return events, nil
}

func prepareVerifiedDistfiles(request Request) (Request, error) {
	if request.Distfiles == nil {
		return request, nil
	}
	if !filepath.IsAbs(request.Distfiles.Directory) {
		return request, fmt.Errorf("phase protocol: verified DISTDIR must be absolute")
	}
	for _, artifact := range request.Distfiles.Artifacts {
		if err := distfiles.Verify(filepath.Join(request.Distfiles.Directory, artifact.Name), artifact); err != nil {
			return request, fmt.Errorf("phase protocol: refusing unverified distfile: %w", err)
		}
	}
	environment := make(map[string]string, len(request.Env)+1)
	for name, value := range request.Env {
		environment[name] = value
	}
	environment["DISTDIR"] = request.Distfiles.Directory
	request.Env = environment
	return request, nil
}

func namespaceSpecs(options NamespaceOptions) []namespaceSpec {
	return []namespaceSpec{
		{name: "network", requested: options.Network, arguments: []string{"--net"}},
		{name: "IPC", requested: options.IPC, arguments: []string{"--ipc"}},
		{name: "mount", requested: options.Mount, arguments: []string{"--mount"}},
		{name: "PID", requested: options.PID, arguments: []string{"--pid", "--fork"}},
	}
}

func namespacesRequested(specs []namespaceSpec) bool {
	for _, spec := range specs {
		if spec.requested {
			return true
		}
	}
	return false
}

func selectNamespaces(specs []namespaceSpec, probe func([]string) error) ([]string, []string) {
	var enabled, warnings []string
	for _, spec := range specs {
		if !spec.requested {
			continue
		}
		if err := probe(spec.arguments); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s namespace isolation unavailable; continuing with remaining protections: %v", spec.name, err))
			continue
		}
		enabled = append(enabled, spec.arguments...)
	}
	return enabled, warnings
}

func warnNamespace(writer io.Writer, warning string) {
	if writer != nil {
		fmt.Fprintf(writer, "arise: warning: %s\n", warning)
	}
}

func isolatedBashCommand(ctx context.Context, request Request, isolateNetwork bool) (*exec.Cmd, Request, error) {
	originalRequest := request
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, request, fmt.Errorf("phase isolation: bubblewrap is required: %w", err)
	}
	args := []string{
		"--die-with-parent", "--new-session", "--unshare-user", "--unshare-pid",
		"--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try",
		"--ro-bind", "/usr", "/usr", "--ro-bind", "/bin", "/bin",
		"--ro-bind", "/sbin", "/sbin", "--ro-bind", "/lib", "/lib",
		"--ro-bind", "/lib64", "/lib64", "--tmpfs", "/tmp", "--proc", "/proc", "--dev", "/dev",
		"--dir", "/etc", "--dir", "/run", "--dir", "/run/arise", "--ro-bind", request.Ebuild, "/run/arise/ebuild",
		"--ro-bind-data", "3", "/run/arise/worker.sh",
	}
	bind := func(mode, source, target string) {
		args = append(args, mode, source, target)
	}
	filesDir := filepath.Join(filepath.Dir(request.Ebuild), "files")
	if info, statErr := os.Stat(filesDir); statErr == nil && info.IsDir() {
		bind("--ro-bind", filesDir, "/run/arise/files")
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return nil, request, fmt.Errorf("phase isolation: inspect FILESDIR: %w", statErr)
	}
	for _, linkerConfig := range []string{"/etc/ld.so.conf", "/etc/ld.so.conf.d"} {
		if _, statErr := os.Stat(linkerConfig); statErr == nil {
			bind("--ro-bind", linkerConfig, linkerConfig)
		} else if !os.IsNotExist(statErr) {
			return nil, request, fmt.Errorf("phase isolation: inspect linker configuration %s: %w", linkerConfig, statErr)
		}
	}
	if request.Environment != "" {
		bind("--ro-bind", request.Environment, "/run/arise/environment")
		request.Environment = "/run/arise/environment"
	}
	if request.Distfiles != nil {
		binding := []string{"--ro-bind", request.Distfiles.Directory, "/run/arise/distfiles"}
		args = append(args, binding...)
		request.Env["DISTDIR"] = "/run/arise/distfiles"
	}
	request.EclassDirs = append([]string(nil), request.EclassDirs...)
	for index, directory := range request.EclassDirs {
		target := fmt.Sprintf("/run/arise/eclasses/%d", index)
		binding := []string{"--ro-bind", directory, target}
		args = append(args, binding...)
		request.EclassDirs[index] = target
	}
	request.UserPatchDirs = append([]string(nil), request.UserPatchDirs...)
	for index, directory := range request.UserPatchDirs {
		target := fmt.Sprintf("/run/arise/user-patches/%d", index)
		args = append(args, "--ro-bind", directory, target)
		request.UserPatchDirs[index] = target
	}
	request.InstallQAChecks = append([]string(nil), request.InstallQAChecks...)
	for index, check := range request.InstallQAChecks {
		target := fmt.Sprintf("/run/arise/install-qa/%d", index)
		args = append(args, "--ro-bind", check, target)
		request.InstallQAChecks[index] = target
	}
	originalWorkDir := request.WorkDir
	originalSourceDir := request.SourceDir
	if request.WorkDir != "" {
		args = append(args, "--bind", request.WorkDir, "/run/arise/work")
		request.WorkDir = "/run/arise/work"
	}
	if request.BuildDir == originalWorkDir && originalWorkDir != "" {
		request.BuildDir = request.WorkDir
	} else if request.BuildDir != "" {
		bind("--bind", request.BuildDir, "/run/arise/build")
		request.BuildDir = "/run/arise/build"
	}
	if request.ConfigRoot != "" {
		bind("--ro-bind", request.ConfigRoot, "/run/arise/config")
		request.ConfigRoot = "/run/arise/config"
	}
	if originalSourceDir != "" && originalWorkDir != "" {
		relative, relativeErr := filepath.Rel(originalWorkDir, originalSourceDir)
		if relativeErr == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			request.SourceDir = filepath.Join(request.WorkDir, relative)
		} else {
			args = append(args, "--bind", originalSourceDir, "/run/arise/source")
			request.SourceDir = "/run/arise/source"
		}
	} else if request.SourceDir != "" {
		args = append(args, "--bind", request.SourceDir, "/run/arise/source")
		request.SourceDir = "/run/arise/source"
	}
	if request.ImageDir != "" {
		bind("--bind", request.ImageDir, "/run/arise/image")
		request.ImageDir = "/run/arise/image"
	}
	rootBindings := []struct {
		source *string
		target string
	}{{&request.RootDir, "/run/arise/root"}, {&request.SysrootDir, "/run/arise/sysroot"}, {&request.BrootDir, "/run/arise/broot"}}
	// Preserve aliases so that DEPEND resolves against the same effective
	// tree when ROOT and SYSROOT refer to the same directory.
	mapped := make(map[string]string)
	for _, binding := range rootBindings {
		if *binding.source == "" {
			continue
		}
		key := filepath.Clean(*binding.source)
		if path, ok := mapped[key]; ok {
			*binding.source = path
			continue
		}
		if key == "/" {
			// The sandbox's native root is already the build system. Never
			// expose the host's entire filesystem via another mount point.
			continue
		}
		mapped[key] = binding.target
		bind("--ro-bind", *binding.source, binding.target)
		*binding.source = binding.target
	}
	if request.TempDir != "" {
		bind("--bind", request.TempDir, "/run/arise/temp")
		request.TempDir = "/run/arise/temp"
	}
	if request.HomeDir != "" {
		bind("--bind", request.HomeDir, "/run/arise/home")
		request.HomeDir = "/run/arise/home"
	}
	if request.LogFile != "" {
		bind("--bind", request.LogFile, "/run/arise/build.log")
		request.LogFile = "/run/arise/build.log"
	}
	remapPhaseEnvironmentPaths(&request, originalRequest, bind)
	if isolateNetwork {
		args = append(args[:7], append([]string{"--unshare-net"}, args[7:]...)...)
	}
	args = append(args, "--", "bash", "--noprofile", "--norc", "/run/arise/worker.sh")
	command := exec.CommandContext(ctx, bwrap, args...)
	// bubblewrap must not inherit an invocation directory that is either
	// inaccessible after isolation or absent from its filesystem view.
	command.Dir = "/"
	request.Ebuild = "/run/arise/ebuild"
	return command, request, nil
}

func remapPhaseEnvironmentPaths(request *Request, original Request, bind func(string, string, string)) {
	mapped := func(path string) (string, bool) {
		for _, pair := range [][2]string{
			{original.TempDir, request.TempDir}, {original.HomeDir, request.HomeDir},
			{original.WorkDir, request.WorkDir}, {original.BuildDir, request.BuildDir},
			{original.ImageDir, request.ImageDir},
		} {
			if pair[0] == "" || path == "" {
				continue
			}
			relative, err := filepath.Rel(pair[0], path)
			if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return filepath.Join(pair[1], relative), true
			}
		}
		return "", false
	}
	outputParent := ""
	if original.SaveEnvironment != "" {
		if path, ok := mapped(original.SaveEnvironment); ok {
			request.SaveEnvironment = path
		} else {
			outputParent = filepath.Dir(original.SaveEnvironment)
			// Bind the parent, since atomic publication renames a temporary
			// sibling over the output. A bind-mounted file cannot be replaced.
			bind("--bind", outputParent, "/run/arise/phase-output")
			request.SaveEnvironment = filepath.Join("/run/arise/phase-output", filepath.Base(original.SaveEnvironment))
		}
	}
	if original.EnvironmentOverlay != "" {
		if path, ok := mapped(original.EnvironmentOverlay); ok {
			request.EnvironmentOverlay = path
		} else if outputParent != "" && filepath.Dir(original.EnvironmentOverlay) == outputParent {
			request.EnvironmentOverlay = filepath.Join("/run/arise/phase-output", filepath.Base(original.EnvironmentOverlay))
		} else {
			bind("--ro-bind", original.EnvironmentOverlay, "/run/arise/phase-input")
			request.EnvironmentOverlay = "/run/arise/phase-input"
		}
	}
}

// Keep the snapshot below Linux's per-string exec limit. Large
// installed trees can use the same read-only helper as dynamic atoms.
func encodeBestVersions(versions map[string]string, haveHelper bool) string {
	if len(versions) == 0 {
		return ""
	}
	// Check the byte budget before allocating or sorting a snapshot
	// that the worker would discard on every phase of a large install.
	size := 0
	for query, version := range versions {
		size += len(query) + len(version) + 2 // tab and newline
		if haveHelper && size >= 120*1024 {
			return ""
		}
	}
	queries := make([]string, 0, len(versions))
	for query := range versions {
		queries = append(queries, query)
	}
	sort.Strings(queries)
	var encoded strings.Builder
	encoded.Grow(size)
	for _, query := range queries {
		encoded.WriteString(query)
		encoded.WriteByte('\t')
		encoded.WriteString(versions[query])
		encoded.WriteByte('\n')
	}
	return encoded.String()
}

func runWorkerCommand(command *exec.Cmd, request Request) ([]Event, error) {
	return runWorkerCommandWithEvents(command, request, nil)
}

func runWorkerCommandWithEvents(command *exec.Cmd, request Request, onEvent func(Event)) ([]Event, error) {
	return runWorkerCommandWithOptions(context.Background(), command, request, 2*time.Second, onEvent)
}

func runWorkerCommandWithCancelGrace(command *exec.Cmd, request Request, cancelGrace time.Duration) ([]Event, error) {
	return runWorkerCommandWithOptions(context.Background(), command, request, cancelGrace, nil)
}

func runWorkerCommandWithOptions(ctx context.Context, command *exec.Cmd, request Request, cancelGrace time.Duration, onEvent func(Event)) ([]Event, error) {
	return runMeasuredWorker(ctx, command, request, cancelGrace, onEvent, nil)
}

// The worker sends the merged declarations once, before dispatch. USE and
// the implicit declaration domain come from the manager's original request.
func checkWorkerUse(line []byte, request Request) (string, error) {
	var check struct {
		RequiredUse *string `json:"required_use"`
		IUSE        *string `json:"iuse"`
		Restrict    string  `json:"restrict"`
	}
	if err := json.Unmarshal(line, &check); err != nil {
		return "", fmt.Errorf("phase worker REQUIRED_USE request: %w", err)
	}
	if check.RequiredUse == nil || check.IUSE == nil {
		return "", fmt.Errorf("phase worker: incomplete REQUIRED_USE request")
	}
	if err := depstring.CheckPackageRequiredUse(*check.RequiredUse, *check.IUSE, request.ImplicitIUSE, request.Env["USE"]); err != nil {
		return "", err
	}
	if check.Restrict != "" {
		use := make(map[string]bool)
		for _, flag := range strings.Fields(request.Env["USE"]) {
			use[flag] = true
		}
		restrict, err := depstring.EvaluatePolicyExpression(check.Restrict, use)
		if err != nil {
			return "", fmt.Errorf("phase worker RESTRICT: %w", err)
		}
		if slices.Contains(restrict, "strip") {
			return "allow-restrict-strip", nil
		}
	}
	return "allow", nil
}

func runMeasuredWorker(ctx context.Context, command *exec.Cmd, request Request, cancelGrace time.Duration, onEvent func(Event), onUsage func(buildusage.Cost)) ([]Event, error) {
	cancelled := configureProcessGroupCancellation(command, cancelGrace, request.Policy.Interactive && request.Phase != "pkg_config")
	command.Env = []string{
		"PATH=" + workerPath(request), "___ARISE_ID=" + request.ID,
		"___ARISE_COMMAND=" + request.Command, "___ARISE_PHASE=" + request.Phase, "___ARISE_EAPI=" + request.EAPI, "___ARISE_EBUILD=" + request.Ebuild,
	}
	if request.Phase == "pkg_config" && len(command.ExtraFiles) == 4 {
		command.Env = append(command.Env, "___ARISE_CONFIG_CONSOLE=1")
	}
	if len(request.ImplicitIUSE) > 0 {
		command.Env = append(command.Env, "___ARISE_IMPLICIT_IUSE="+strings.Join(request.ImplicitIUSE, " "))
	}
	if request.Environment != "" {
		command.Env = append(command.Env, "___ARISE_ENVIRONMENT="+request.Environment)
	}
	if request.EnvironmentOverlay != "" {
		command.Env = append(command.Env, "___ARISE_ENVIRONMENT_OVERLAY="+request.EnvironmentOverlay)
	}
	if request.SaveEnvironment != "" {
		command.Env = append(command.Env, "___ARISE_SAVE_ENVIRONMENT="+request.SaveEnvironment)
	}
	if len(request.RequiredHooks) != 0 {
		command.Env = append(command.Env, "___ARISE_REQUIRED_HOOKS="+strings.Join(request.RequiredHooks, " "))
	}
	if request.RequireDefaultSetup {
		command.Env = append(command.Env, "___ARISE_DEFAULT_SETUP=1")
	}
	if request.SourceMetadataSHA256 != "" {
		command.Env = append(command.Env, "___ARISE_CHECK_METADATA=1")
	}
	if request.EmitMetadata || request.SourceMetadataSHA256 != "" {
		command.Env = append(command.Env, "___ARISE_EMIT_METADATA=1")
	}
	if request.Policy.Configured && request.Policy.Strip {
		command.Env = append(command.Env, "___ARISE_STRIP=1")
		if slices.Contains(request.Policy.Restrict, "strip") {
			command.Env = append(command.Env, "___ARISE_RESTRICT_STRIP=1")
		}
	} else {
		command.Env = append(command.Env, "___ARISE_STRIP=0")
	}
	if len(request.Phases) != 0 {
		command.Env = append(command.Env, "___ARISE_PHASES="+strings.Join(request.Phases, "\n"))
	}
	if len(request.EclassDirs) != 0 {
		command.Env = append(command.Env, "___ARISE_ECLASS_DIRS="+strings.Join(request.EclassDirs, "\n"))
	}
	if len(request.UserPatchDirs) != 0 {
		command.Env = append(command.Env, "___ARISE_USER_PATCH_DIRS="+strings.Join(request.UserPatchDirs, "\n"))
	}
	if len(request.InstallQAChecks) != 0 {
		command.Env = append(command.Env, "___ARISE_INSTALL_QA_CHECKS="+strings.Join(request.InstallQAChecks, "\n"))
	}
	if len(request.HasVersion) != 0 {
		queries := make([]string, 0, len(request.HasVersion))
		for query := range request.HasVersion {
			queries = append(queries, query)
		}
		sort.Strings(queries)
		var encoded strings.Builder
		for _, query := range queries {
			encoded.WriteString(query)
			if request.HasVersion[query] {
				encoded.WriteString("\t1\n")
			} else {
				encoded.WriteString("\t0\n")
			}
		}
		command.Env = append(command.Env, "___ARISE_HAS_VERSION="+encoded.String())
	}
	if snapshot := encodeBestVersions(request.BestVersion, request.QueryHelper != ""); snapshot != "" {
		command.Env = append(command.Env, "___ARISE_BEST_VERSION="+snapshot)
	}
	if request.QueryHelper != "" {
		// Pin the executable before runuser and the sandbox. O_PATH leaves
		// execute permission checks to the worker and grants no read access.
		// Append after the script and optional pkg_config console streams.
		helper, err := os.OpenFile(request.QueryHelper, unix.O_PATH, 0)
		if err != nil {
			return nil, fmt.Errorf("phase worker: open version query helper: %w", err)
		}
		defer helper.Close()
		helperFD := 3 + len(command.ExtraFiles)
		command.ExtraFiles = append(command.ExtraFiles, helper)
		sysroot := request.QuerySysrootVDB
		if sysroot == "" {
			sysroot = request.QueryRootVDB
		}
		command.Env = append(command.Env,
			fmt.Sprintf("___ARISE_QUERY_FD=%d", helperFD),
			"___ARISE_QUERY_ROOT_VDB="+request.QueryRootVDB,
			"___ARISE_QUERY_SYSROOT_VDB="+sysroot,
			"___ARISE_QUERY_BROOT_VDB="+request.QueryBrootVDB,
		)
	}
	command.Env = append(command.Env, "FILESDIR="+filepath.Join(filepath.Dir(request.Ebuild), "files"))
	paths := request.PathVariables()
	for _, name := range []string{"EPREFIX", "ROOT", "EROOT", "SYSROOT", "ESYSROOT", "BROOT", "D", "ED"} {
		command.Env = append(command.Env, name+"="+paths[name])
	}
	if request.CompilerFIFO != "" {
		command.Env = append(command.Env, "___ARISE_COMPILER_FIFO="+request.CompilerFIFO, "___ARISE_COMPILER_OPTS="+request.Env["MAKEOPTS"])
	}
	if request.BuildDir != "" {
		command.Env = append(command.Env, "PORTAGE_BUILDDIR="+request.BuildDir)
	}
	if request.ConfigRoot != "" {
		command.Env = append(command.Env, "PORTAGE_CONFIGROOT="+request.ConfigRoot)
	}
	if request.WorkDir != "" {
		command.Env = append(command.Env, "WORKDIR="+request.WorkDir)
	}
	if request.SourceDir != "" {
		command.Env = append(command.Env, "S="+request.SourceDir)
	}
	if request.TempDir != "" {
		command.Env = append(command.Env, "T="+request.TempDir, "TMPDIR="+request.TempDir, "TMP="+request.TempDir, "TEMP="+request.TempDir)
	}
	if request.HomeDir != "" {
		command.Env = append(command.Env, "HOME="+request.HomeDir)
	}
	if request.LogFile != "" {
		command.Env = append(command.Env, "PORTAGE_LOG_FILE="+request.LogFile)
	}
	if request.Package != (PackageIdentity{}) {
		command.Env = append(command.Env,
			"CATEGORY="+request.Package.Category, "PN="+request.Package.PN,
			"PV="+request.Package.PV, "PR="+request.Package.PR,
			"P="+request.Package.P, "PVR="+request.Package.PVR,
			"PF="+request.Package.PF, "SLOT="+request.Package.Slot,
			"PORTAGE_REPO_NAME="+request.Package.Repository,
		)
	}
	names := make([]string, 0, len(request.Env))
	for name := range request.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	// Direct worker requests may bypass profile projection. Apply the
	// final unset list only to incoming values, never to saved phase state.
	unset := strings.Fields(request.Env["ENV_UNSET"])
	shellNames := request.profileShellNames
	if slices.Contains(unset, "USE_EXPAND") || slices.Contains(unset, "USE_EXPAND_IMPLICIT") || slices.Contains(unset, "USE_EXPAND_UNPREFIXED") {
		// A direct caller may have supplied both the group declarations
		// and the instruction to unset them. Capture the names before exec.
		extra, err := gentooling.ProfileShellVariables(request.EAPI, request.Env)
		if err != nil {
			return nil, fmt.Errorf("phase protocol: %w", err)
		}
		shellNames = slices.Concat(shellNames, extra)
	}
	if len(shellNames) > 0 {
		command.Env = append(command.Env, "___ARISE_PROFILE_SHELL_NAMES="+strings.Join(shellNames, " "))
	}
	command.Env = appendWorkerLocale(command.Env, request.Env, unset)
	for _, name := range names {
		value := request.Env[name]
		if private, ok := lifecycleVariables[name]; ok {
			command.Env = append(command.Env, private+"="+value)
			continue
		}
		switch name {
		case "LC_ALL", "LC_CTYPE", "LC_COLLATE", "LANG":
			continue // handled by appendWorkerLocale
		// PMS 7.3.1 allows an unset EAPI for both metadata and phases.
		// Only the worker's private copy comes from the header check.
		case "EAPI":
			continue
		}
		if !safeToken.MatchString(name) || strings.HasPrefix(name, "___ARISE_") || packageEnvironmentReserved[name] {
			return nil, fmt.Errorf("phase protocol: unsafe environment key %q", name)
		}
		if !gentooling.ExcludePhaseVariable(name) && !slices.Contains(unset, name) {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	var stderr bytes.Buffer
	stdout, pipeErr := command.StdoutPipe()
	if pipeErr != nil {
		return nil, fmt.Errorf("phase worker stdout pipe: %w", pipeErr)
	}
	var decision io.WriteCloser
	if request.Command == "run_phase" || request.Command == "run_phases" {
		decision, pipeErr = command.StdinPipe()
		if pipeErr != nil {
			return nil, fmt.Errorf("phase worker decision pipe: %w", pipeErr)
		}
	}
	command.Stderr = &stderr
	if startErr := command.Start(); startErr != nil {
		return nil, startErr
	}
	finishUsage := buildusage.Monitor(command.Process.Pid, onUsage)
	decoder := &Decoder{id: request.ID}
	reader := bufio.NewReader(stdout)
	var events []Event
	var decodeErr, useErr error
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			if len(bytes.TrimSpace(line)) != 0 {
				decodeErr = fmt.Errorf("truncated event without newline")
			}
			break
		}
		if err != nil {
			decodeErr = err
			break
		}
		if bytes.HasPrefix(line, []byte(`{"required_use":`)) {
			if decision == nil || decoder.Finished() {
				decodeErr = fmt.Errorf("unexpected REQUIRED_USE request")
				break
			}
			var reply string
			reply, useErr = checkWorkerUse(line, request)
			if useErr == nil && request.SourceMetadataSHA256 != "" {
				useErr = checkSourceFingerprint(request, events, true)
			}
			if useErr == nil {
				_, useErr = io.WriteString(decision, reply+"\n")
			}
			// EOF denies the request. Always release a waiting worker.
			decision.Close()
			decision = nil
			continue
		}
		var event Event
		if err := json.Unmarshal(line, &event); err != nil {
			decodeErr = err
			break
		}
		if err := decoder.accept(event); err != nil {
			decodeErr = err
			break
		}
		events = append(events, event)
		if onEvent != nil {
			onEvent(event)
		}
	}
	if decision != nil {
		decision.Close()
	}
	if decodeErr != nil {
		stdout.Close()
	}
	runErr := command.Wait()
	if finishUsage != nil {
		finishUsage(command.ProcessState)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("phase worker protocol: %w; stderr: %s", decodeErr, strings.TrimSpace(stderr.String()))
	}
	if cancelled.Load() {
		sequence := uint64(1)
		if len(events) != 0 {
			sequence = events[len(events)-1].Sequence + 1
		}
		events = append(events, Event{
			Protocol: Version, ID: request.ID, Sequence: sequence,
			Kind: "signal", Stream: "control", Message: "cancellation requested; worker process group terminated",
		})
		// Wait reports the signal that killed the child. Preserve the original
		// cancellation cause so the executor distinguishes it from a build failure.
		cause := ctx.Err()
		if cause == nil {
			cause = context.Canceled
		}
		if runErr == nil {
			return events, fmt.Errorf("phase worker: cancelled: %w", cause)
		}
		return events, fmt.Errorf("phase worker: cancelled: %v: %w", runErr, cause)
	}
	if useErr != nil {
		return events, fmt.Errorf("phase worker: %w", useErr)
	}
	if !decoder.Finished() {
		if runErr != nil && len(events) == 0 {
			return nil, fmt.Errorf("phase isolation: worker did not start: %w; stderr: %s", runErr, strings.TrimSpace(stderr.String()))
		}
		return events, fmt.Errorf("phase worker protocol: stream ended before terminal result; stderr: %s", strings.TrimSpace(stderr.String()))
	}
	if runErr != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return events, fmt.Errorf("phase worker: %w; stderr: %s", runErr, detail)
		}
		return events, fmt.Errorf("phase worker: %w", runErr)
	}
	if exitCode := events[len(events)-1].ExitCode; exitCode == nil || *exitCode != 0 {
		return events, fmt.Errorf("phase worker protocol: terminal exit status does not match successful process exit")
	}
	if request.SourceMetadataSHA256 != "" {
		if decision != nil {
			return events, fmt.Errorf("phase worker omitted the source metadata check")
		}
		if err := checkSourceFingerprint(request, events, false); err != nil {
			return events, err
		}
	}
	return events, nil
}

// EbuildPathVariable renders ROOT-family path variables according to the EAPI
// trailing-slash contract. Since EAPI 7, the native system root is empty.
func EbuildPathVariable(eapi, path string) string {
	if eapis.Lookup(eapi).Executable && path != "" {
		return strings.TrimSuffix(filepath.Clean(path), "/")
	}
	return path
}

func configureProcessGroupCancellation(command *exec.Cmd, grace time.Duration, detach bool) *atomic.Bool {
	cancelled := &atomic.Bool{}
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	// A separate group still inherits /dev/tty. A session leader also
	// leads its own process group, so cancellation can still signal -pid.
	if detach {
		command.SysProcAttr.Setsid = true
	} else {
		command.SysProcAttr.Setpgid = true
	}
	command.Cancel = func() error {
		cancelled.Store(true)
		if command.Process == nil {
			return nil
		}
		pid := command.Process.Pid
		err := syscall.Kill(-pid, syscall.SIGTERM)
		if err != nil && err != syscall.ESRCH {
			return err
		}
		time.AfterFunc(grace, func() {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		})
		return nil
	}
	// Bound Cmd.Wait after the context fires even when a descendant inherited
	// stdout/stderr or ignored TERM. os/exec performs its own final Process.Kill
	// after this delay; the timer above applies the same escalation to the group.
	command.WaitDelay = grace + time.Second
	return cancelled
}

//go:embed worker.sh
var bashWorker string

type Decoder struct {
	decoder  *json.Decoder
	id       string
	next     uint64
	finished bool
}

func NewDecoder(reader io.Reader, requestID string) *Decoder {
	return &Decoder{decoder: json.NewDecoder(reader), id: requestID}
}

func (d *Decoder) Next() (Event, error) {
	if d.finished {
		var trailing json.RawMessage
		err := d.decoder.Decode(&trailing)
		if err == io.EOF {
			return Event{}, io.EOF
		}
		if err != nil {
			return Event{}, fmt.Errorf("phase protocol: invalid data after terminal result: %w", err)
		}
		return Event{}, fmt.Errorf("phase protocol: event after terminal result")
	}
	var event Event
	if err := d.decoder.Decode(&event); err != nil {
		return Event{}, err
	}
	if err := d.accept(event); err != nil {
		return Event{}, err
	}
	return event, nil
}

func (d *Decoder) accept(event Event) error {
	if d.finished {
		return fmt.Errorf("phase protocol: event after terminal result")
	}
	if event.Protocol != Version || event.ID != d.id {
		return fmt.Errorf("phase protocol: event envelope mismatch")
	}
	if event.Sequence != d.next {
		return fmt.Errorf("phase protocol: event sequence %d, want %d", event.Sequence, d.next)
	}
	d.next++
	switch event.Kind {
	case "phase", "log", "qa":
		if event.ExitCode != nil {
			return fmt.Errorf("phase protocol: non-result event has exit status")
		}
	case "metadata":
		if event.ExitCode != nil || !safeToken.MatchString(event.Class) {
			return fmt.Errorf("phase protocol: invalid metadata event")
		}
	case "elog":
		if event.ExitCode != nil || !map[string]bool{"INFO": true, "LOG": true, "WARN": true, "ERROR": true, "QA": true}[event.Class] {
			return fmt.Errorf("phase protocol: invalid elog event")
		}
	case "result":
		if event.ExitCode == nil {
			return fmt.Errorf("phase protocol: result event lacks exit status")
		}
		d.finished = true
	default:
		return fmt.Errorf("phase protocol: unknown event kind %q", event.Kind)
	}
	return nil
}

func (d *Decoder) Finished() bool {
	return d.finished
}

// A script file gives eclasses ordinary Bash flags. With bash -c, $-
// contains a "c" which set cannot restore, leaving pathname expansion
// disabled in readme.gentoo-r1. Avoid a pathname in a writable build tree.
func workerScript() (*os.File, error) {
	fd, err := unix.MemfdCreate("arise-worker", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "arise-worker")
	if _, err = f.WriteString(bashWorker); err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = f.Chmod(0444) // runuser must be able to reopen the descriptor.
	}
	if err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_GROW|unix.F_SEAL_SHRINK|unix.F_SEAL_SEAL)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
