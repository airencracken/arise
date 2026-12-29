# Design constraints

The [punchlist](../../PUNCHLIST.md) owns priority and completion criteria.
These short notes retain design decisions for unfinished work. Proposed
commands and providers are not implemented support claims.

| Work | Constraints |
|---|---|
| Estimates | [History, uncertainty, parallel ETA and opt-in reporting](BUILD_TIME_ESTIMATION_PLAN.md) |
| Output | [Plan/progress grammar](PACKAGE_OUTPUT_UX_PLAN.md), [color](COLOR_CONFIGURATION_PLAN.md), [recovery status](JOURNAL_RECOVERY_UX_PLAN.md) |
| Continuation | [Approval, resume and bounded retries](EXECUTION_RECOVERY_PLAN.md) |
| Recovery | [Filesystem snapshots](FILESYSTEM_SNAPSHOT_ROLLBACK_PLAN.md), [lifecycle capture](LIFECYCLE_TRANSACTION_PLAN.md) |
| Diagnostics | [Read-only evidence and separately approved writes](DIAGNOSTIC_INTELLIGENCE_PLAN.md) |
| Phase queries | [State-bound static/runtime queries](PHASE_QUERY_PREFLIGHT_PLAN.md) |
| Performance | [Equivalent inputs, profiles and budgets](PERFORMANCE_IMPROVEMENT_PLAN.md) |
| Libraries | [Pure-Go solver boundary](SOLVER_LIBRARY_PLAN.md) |
| Remote builds | [Tinderbox requests, signed receipts, and self-hosted workers](TINDERBOX.md) |
| Gentoo listing | [Separately authorized listing request](OVERLAY_LISTING_READINESS.md) |

## Try the read-only plan explorer

Build the optional Bubble Tea prototype from source. The default binary
doesn't link the UI. There is no ebuild USE flag yet.

```sh
make tui
./arise-tui explore media-video/ffmpeg
./arise-tui explore @world
```

Type `/x265`, press Enter, then Space. Compare the original plan with the
preview. A dropped build leaves the plan. An unmerge removes an installed
package. Download and serial merge estimates count only known costs. The
fractions show coverage. Build times depend on readable merge history.

| Key | Action |
|---|---|
| `/`, Enter | Find a flag or package in the original plan |
| `h` / `l`, `j` / `k` | Switch packages and move between flags |
| Space | Toggle a flag unless the profile locks it |
| Tab | Switch between USE and the scrollable plan |
| `u`, `y`, `r` | Undo, redo, or reset |
| `c` | Cycle a proposed optimization option to append to CFLAGS |
| `g`, `m` | Exit and print DOT or Mermaid for a verified build plan |
| `q` | Discard the session |

Each session loads the index, installed state, and configuration once.
A package preview enables new USE checks. A world preview also enables
deep updates. Each USE edit reruns resolution and independent validation
against the session snapshot. Compiler options are drafts only. They
don't trigger rebuilds or change the estimates. Restart after external
changes. Review the suggested `package.use` lines and run a fresh
`--pretend` before installing.

For scripts, put the target first. Repeat `--use` to combine choices.
JSON includes the original and edited actions. A blocked result has a
`problem` and no comparison. Graph arrows run from prerequisite to
dependent build. Graphs omit already satisfied dependencies, include
cycle ordering, and are unavailable for plans with removals.

```sh
./arise-tui --json explore @world --use=media-video/ffmpeg:0:-x265
./arise-tui explore media-video/ffmpeg --use=-x265 --graph dot > plan.dot
./arise-tui explore media-video/ffmpeg --graph mermaid > plan.mmd
```

Run `make test-tui` for the tagged CLI tests and `make test-explore` for
a Bubblewrap comparison with fresh previews in a disposable root. Before
packaging, evaluate long repair plans, blocked originals with no editable
actions, input changes during a session, and the offline vendor cost.
