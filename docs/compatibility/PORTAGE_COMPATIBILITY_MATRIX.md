# Portage Compatibility Matrix

This is the tracking ledger for Arise's user-visible Portage compatibility.
The original CLI inventory used the `emerge(1)` manual from Portage 3.0.81.2.
Help output alone omits options and interaction semantics.
The [December audit](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/audits/RESCUE_2026-12-11.md) used 3.0.82.2-r1
for binary cross-reading, package creation, and version checks.

Status values are `supported`, `partial`, `planned`, and `not-applicable`.
`Supported` requires a behavior test, not merely successful parsing.

For the three test tracks, see [compatibility and recovery](../../COMPATIBILITY.md).
For ebuild semantics, see [PMS conformance and remaining checks](PMS.md).

## Resolver CLI (P3)

| Portage interface | Arise spelling/value | Status | Enforcement |
|---|---|---|---|
| `-p`, `--pretend` | same | supported | registration and zero-mutation tests |
| `-a`, `--ask` | same | supported subset | declined source/resume/remote binary and empty-update paths preserve package/world/checkpoint state; supplied empty-update approvals are validated |
| `--resume`, `--skipfirst` | same | partial | pending explicit CPVs, same-version rebuilds under update mode, original world favorites, and read-only skip/decline covered; new checkpoints restore build, binary, signature, and job options and require matching root, configuration, world, and VDB paths; completed resumes reject package-only approval |
| `-u`, `--update` | same | supported | resolver config and live pretend matrix |
| `-D`, `--deep` | same | supported | dependency-depth tests |
| `-N`, `--newuse` | same | supported | USE transition fixtures |
| `--changed-use` | same | supported | reinstall classification tests |
| `--changed-deps` | same | supported | installed/current dependency tests |
| explicit package reinstall | same default behavior | supported | a same-version directly named atom reinstalls; update mode, sets, and dependencies retain it |
| `--unmerge` | `uninstall TARGET` | partial | accepts unqualified installed names; rejects ambiguous targets and removals that introduce broken dependencies, whereas Portage permits unsafe removal with warnings |
| `-n`, `--noreplace` | same | supported | suppresses the default same-version explicit reinstall without suppressing upgrades |
| `-v`, `--verbose` | same | supported subset | package reasons and USE details; resolver internals are excluded |
| resolver diagnostics | `--debug` | Arise extension | stage/solver timings and bounded decision ledger are debug-only |
| `--dynamic-deps[=y/n]` | boolean `--dynamic-deps` | partial | behavior tested; value syntax pending |
| `--complete-graph[=y/n]` | boolean `--complete-graph` | partial | reverse-graph tests; value syntax pending |
| `--with-bdeps=y/n/auto` | same | supported | dependency-class matrix |
| `--keep-going` | same | supported | bounded conflict/cancellation tests |
| `--backtrack=N` | same | supported | hard-ceiling and deterministic ledger tests |
| `-e`, `--emptytree` | same | partial | canonical spellings and bounded regression covered; equivalent live outcome/timing gate open |
| `-O`, `--nodeps` | same | partial | emits an unverified diagnostic plan with `skipped-nodeps`; CLI returns nonzero and refuses uncertified execution; command-level tests preserve world/resume |
| `-o`, `--onlydeps` | same | supported | root/dependency action tests |
| `--root-deps=VALUE` | same | partial | domain policy tested; full value matrix open |
| `-k`, `--usepkg` | same | partial | compatible local XPAK/GPKG selection and transactional install/upgrade; trusted signed Arise GPKGs with current environments support [setup, install, and removal hooks](PMS.md#check-a-binary-replacement). Legacy hook environments and binary dependency coverage remain open |
| `-K`, `--usepkgonly` | same | partial | compatible local selection rejects absent candidates or unsupported required lifecycle hooks before ROOT mutation |
| `-g`, `--getbinpkg` | same | partial | one `Packages` index per host supplies planning candidates; source fallback during selection; archives acquired after confirmation; full binary lifecycle support remains open |
| `-G`, `--getbinpkgonly` | same | partial | metadata-only pretend/declined-ask; confirmed dependency-plus-target acquisition and binary execution tested; unsupported required lifecycle hooks reject |
| `-b`, `--buildpkg` | same | supported | deterministic GPKG publication followed by normal installation |
| `-B`, `--buildpkgonly` | same | supported subset | source archive production with installed build tools; no payload, VDB, world, or merge-timing update; selected binary install actions are rejected |
| `--binpkg-require-signature` | Arise extension | supported subset | signed GPKG required at acquisition, preflight, and extraction. Rejects legacy XPAK. Production key rotation remains open |
| `--binpkg-respect-use` | same | supported | IUSE-domain USE matching plus available CHOST, ABI, repository, and slot metadata |
| `-j`, `--jobs=N` | same | supported subset | shared dependency-aware scheduler, full graph preflight, serialized package commits, cancellation, and real-worker tests |
| `-l`, `--load-average=N` | same | supported | context-aware scheduler throttle and configuration tests |
| `--resolver-timeout=DURATION` | Arise extension | supported | structured context cancellation tests |

The executable registration subset lives in
`cmd/arise/main_test.go:TestP3CanonicalResolverFlagsRegistered`. It is a P3
subset of the man-page inventory, not a claim of full emerge CLI parity.

## Environment

| Variable | Meaning | Status | Enforcement |
|---|---|---|---|
| `ROOT` | target filesystem root | supported | path/config and resolver domain tests |
| `EPREFIX` | [Gentoo Prefix](../../COMPATIBILITY.md#gentoo-prefix) | partial | Installed queries, selected diagnostics, source previews, GPKG creation, and local `-K` installs on mounted roots with matching offsets. Live Prefix merges, binary relocation, and repairs remain open. |
| `PORTAGE_CONFIGROOT` | configuration root | supported | config loading tests |
| `PORTDIR` | primary repository | supported | CLI default tests |
| `DISTDIR` | distfile cache | supported | CLI/fetch tests |
| `PKGDIR` | binary package directory | supported subset | XPAK/GPKG selection, newest compatible build ID, ABI subslot preservation, and Portage cross-read tests |
| `PORTAGE_TMPDIR` | work/resume base | partial | paths tested; lifecycle parity is P4 |
| `PORTAGE_BINHOST` | binary hosts | supported subset | ordered index metadata, bounded parsing, compatible instance selection, post-confirmation closure acquisition, advertised digest/size checks, and GPKG Manifest verification; full lifecycle and external-host recovery matrix remain open |
| `FEATURES` | execution/package features | partial | typed P4 policy; precedence open |
| `USE`, `ACCEPT_KEYWORDS`, `ACCEPT_LICENSE` | resolver policy | supported | layered config tests |
| `MAKEOPTS`, `CFLAGS`, `CXXFLAGS` | build environment | partial | P4 differential gate open |
| `PORTAGE_LOG_FILE` | durable package log path | supported subset | reserved identity and package-log tests |
| `PORTAGE_LOG_FILTER_FILE_CMD` | post-build log filter | supported | success/failure boundary tests |
| `PORTAGE_ELOG_CLASSES` | selected elog classes | supported | class selection tests |
| `PORTAGE_ELOG_SYSTEM` | elog sinks | partial | echo/save/save-summary/syslog; mail/custom fail visibly |
| `ARISE_CPU_PROFILE` | Arise diagnostic extension | supported | all-command interrupted profiles |
| `ARISE_GO_TRACE` | Go scheduler, blocking, and syscall trace | supported | all-command normal/interrupted profiles |
| `ARISE_HEAP_PROFILE` | live-heap profile written at termination | supported | all-command normal/interrupted profiles |
| `ARISE_ALLOCS_PROFILE` | cumulative allocation profile written at termination | supported | all-command normal/interrupted profiles |

These four diagnostic extensions are exercised by
`support/perf/profile-p3-matrix.sh`.
The harness probes every external profiler before invoking it: Go runtime
profiles are always collected, `perf` is used only when its operation succeeds,
and the additional `strace -f -c` pass is both capability-gated and opt-in.

## Configuration files and directories

| Path relative to `/etc/portage` | Status | Enforcement/notes |
|---|---|---|
| `make.conf` | supported | assignments, incremental variables, command precedence |
| `repos.conf` | supported | order, masters, priority, and overlay identity |
| `package.use` | supported | file/directory order, atoms, and USE changes |
| `package.accept_keywords` | supported | ordered candidate visibility |
| `package.license` | supported | ordered package license policy |
| `package.mask` | supported | repository/profile/user stacking and reasons |
| `package.unmask` | supported | stacked unmask restoration |
| `package.env` and `env/` | supported | ordered selection, safe paths, and precedence |
| selected profile stack | supported | parent traversal and package policy layers |
| `sets/` | planned | custom set parity open |
| `bashrc`, `package.bashrc` | planned | P4 execution ABI |

Important `make.conf` variables are tracked independently from file parsing:

| Variable | Status | Enforcement/notes |
|---|---|---|
| `CONFIG_PROTECT`, `CONFIG_PROTECT_MASK` | partial | regular files, mask precedence, counters, and protected local symlinks covered. [Pending filenames differ in CONTENTS](../../COMPATIBILITY.md#test-a-prefix-upgrade). Incoming symlink comparisons remain open |
| `FEATURES` | partial | typed execution/logging policy; full Portage precedence matrix open |
| `PORTAGE_LOGDIR` | partial | durable ordinary/split/compressed package logs; directory differential open |
| `PKGDIR`, `DISTDIR`, `PORTAGE_TMPDIR` | partial | paths consumed; full lifecycle differential open |

## Installed-state and mutation files

| Interface | Status | Enforcement/notes |
|---|---|---|
| `/var/db/pkg/*/*/CONTENTS` | partial | Portage root-relative obj/dir/sym records; empty packages publish exactly zero bytes; full metadata differential open |
| `environment.bz2` | partial | native deterministic snapshot and decompression tests; old-lifecycle discovery strips stale sandbox/preload execution controls; variable differential open |
| `NEEDED`, `NEEDED.ELF.2` | partial | native ELF dynamic-section generation; multilib corpus differential open |
| `BUILD_TIME`, package/global `COUNTER` | partial | VDB-locked journaled allocation and rollback; Portage differential open |
| installed built slot bindings | partial | new merges expand `:=` to explicit `slot/subslot=` metadata; unexpanded historical `:=` is not treated as a concrete rebuild binding |
| `/var/lib/portage/world` | supported subset | locked atomic deselect and explicit world maintenance preserve mode/ownership; optional saved-plan approval remains state-bound; constrained moves, provably redundant constraints, concurrent-change rejection, interruption safety, alternate roots, and disposable-root Portage repair parity are covered |
| `/var/log/emerge.log` | partial | locked compatibility projection; readers tolerate historical NUL padding and append fails closed on NUL-corrupt logs; wider tool-format differential open |
| Portage VDB lock | supported subset | held across ownership validation, recovery, mutation, and commit |

## Maintenance commands

| Portage interface | Arise spelling/value | Status | Enforcement |
|---|---|---|---|
| installed `pkg_config` phase | `arise config ATOM` | supported subset | persisted lifecycle and legacy installed-environment tests; wider EAPI/package differential corpus remains open |
| `dispatch-conf` | `arise dispatch-conf` | partial | recursive/explicit discovery, decisions, safe three-way premerge, atomic confined archives, hooks, mixed-file diffs, staged key selection, configurable visual merge, version history, and confirmed single-file restore. Session-wide rollback and full command differential coverage remain open |
| `emaint --check/--fix world` | `arise maintain world --check/--fix` | supported subset | deterministic text/JSON checks, configured-repository coverage, direct explicit repair, optional state-bound saved plans, constrained package moves, mask handling, provably redundant constraint cleanup, lock-time revalidation, interruption-safe atomic repair, alternate-root isolation, and disposable-root Portage repair parity |
| `emaint --check/--fix moveinst` | `arise maintain moveinst --check/--fix` | supported subset | ordered move/slotmove and five dependency-class updates, repository scoping/main fallback, VDB locking, state revalidation, journal rollback, alternate-root isolation, and disposable-root Portage parity |
| `emaint --check/--fix merges`, `--purge` | `arise maintain merges --check/--fix/--purge` | supported subset | strict failed-merge tracking, confined journaled VDB cleanup, exact-atom Arise rebuild, durable recovery across rebuild failure, pretend, and idempotence tests |
| `emaint --check/--fix cleanresume` | `arise maintain resume --check/--fix` (`cleanresume` alias) | supported subset | strict Arise/Portage resume validation, dual locking, unrelated mtimedb-key preservation, atomic cleanup, and rollback tests |
| `perl-cleaner --modules/--allmodules/--libperl/--all/--reallyall` | `arise perl-cleaner` with the same mode; `--resume` | supported | VDB-derived ABI works without Perl/Python runtimes; typed module/libperl evidence, perl-core/virtual preclean, resolver-backed repair, integrity-bound resumable context plus per-package progress, independent final audit, exact known-leftover policy, and journaled deletion, unknown-leftover reporting, mode/adversarial/fuzz/rollback tests, live-host modules parity, and bubblewrap-isolated differentials for every mode union, preclean, libperl, and leftovers |
| no direct Portage equivalent | [`arise python-cleaner`](../rescue.md) | supported recovery subset | static inventory and optional executable probes, JSON v2, slot-aware repair groups, staged resume, and validated python-exec publication. Unavailable consumer removal needs explicit permission and an orphan check. Interpreter and unowned file removal remain manual |

## Maintenance rules

1. Review installed `emerge(1)`, `make.conf(5)`, and Portage configuration
   manuals when the reference version changes.
2. Add a matrix row before advertising compatibility.
3. A registered flag with missing value/interaction semantics remains partial.
4. Live probes compare normalized outcomes; parsing success never closes a row.
5. Unsupported enabled behavior must fail visibly before mutation.
