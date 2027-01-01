# Design constraints

The [punchlist](../../PUNCHLIST.md) owns priority and completion criteria.
These short notes retain design decisions for unfinished work. Proposed
commands and providers are not implemented support claims.

| Work | Constraints |
|---|---|
| Interactive resolution | [Conflict choices, keyword trials, and cost comparisons](INTERACTIVE_RESOLUTION.md) |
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

## Inspect installed software

These reports run in the standard build. Each also accepts `--json` for
scripts. Use `--verbose` for full evidence on every match. An exact name
wins over partial matches.

| Question | Command |
|---|---|
| Which package installed a command or symlink? | `arise commands emerge` |
| Which commands came with a package? | `arise commands --package sys-apps/coreutils` |
| Who provides this library, and which files use it directly? | `arise libraries libssl.so.3` |
| Which libraries does a package provide or use? | `arise libraries --package net-misc/openssh` |
| Which packages were built with a flag, and what sets it today? | `arise use --flag ssl` |
| Which repositories have installed packages? | `arise overlays --verbose` |
| Where do the system selection links point? | `arise alternatives` |

Commands searches ownership records in standard command directories. It
doesn't evaluate aliases, check executable permissions, or resolve the
shell's PATH. Libraries groups recorded SONAMEs and direct consumers by ABI.
Missing ELF records, runtime loading, and local files can affect the result.
Run `arise doctor linkage` to check the installed files.

## System dashboard

See the [terminal dashboard guide](../dashboard.md) for pending changes,
remote review, the read-only plan explorer, and build history.

### Time to a visible plan

Run `make build tui`, then `python3 -B scripts/bench-dashboard.py --runs 7`
on Gentoo with Bubblewrap, Python 3.11 or newer, and pyte. Pass `--cli`
and `--tui` with paths to test packaged binaries. The
[benchmark](../../scripts/bench-dashboard.py) drives a real terminal in a
disposable root with 128 installed packages and eight dependency chains.
It checks the displayed package order against a fresh CLI plan and compares
DOT exports byte for byte at 120×30 and 42×13.

Median milliseconds on amd64 with Go 1.27.5, comparing `d0927f0` with
`b2e8521` on December 29, 2026. Startup includes the sandbox and a new
process. The filesystem cache stayed warm. These synthetic plans exercise
the UI and resolver together. They do not predict a live world update.

| Operation | Samples per build | Before | After |
| --- | ---: | ---: | ---: |
| Start dashboard and show installed count | 7 | 39 | 38 |
| Open explorer with 65 builds | 7 | 67 | 65 |
| Enable a flag and show 129 builds | 35 | 92 | 92 |
| Restore the original 65 builds | 28 | 10 | 10 |
| Stage 128 requests in a burst and open Pending | 7 | 304 | 187 |
| Refresh Pending with `r` | 7 | 203 | 75 |

Keep the 120 ms delay for rapid queue edits. Opening Pending wakes the
waiting preview. Explicit refresh and stage completion start a fresh
preview immediately. Late results cannot replace a newer review.

With background health checks enabled, the benchmark times the menu and
the installed count separately. On the same fixture, seven launches on
December 29 gave a median of 37 ms to navigate and 183 ms to display the
health result. That includes a 150 ms delay before scanning, so opening
another view immediately skips the scan. Staging 128 requests took 190 ms
and refreshing took 73 ms. Run `make test-explore` to check shared
dependencies, policy changes, and draft exchange between builds.

## Packaging measurements

Keep the dashboard optional. The source ebuild adds 14 linked Go modules
with `USE=tui` (53 versus 39), including Bubble Tea and Lip Gloss. No
additional shared libraries are required. The static executables also
ran without a host dynamic loader. Both builds include CLI previews and
DOT and Mermaid export. Check the installed feature with `arise help tui`.

Portage built 0.1.14 (`dc1945f`) with the `arise-release` template
`259cb37` on amd64 with Go 1.27.5. Each build used a local Git archive of the tagged source
and the release vendor archive, a separate build directory, and a network-isolated
namespace. Run `ebuild FILE clean install` for each combination with
`info -test` and check the files under `image/` after stripping.
Installed size uses apparent bytes (from `du -sb image`) and includes
the manual, Info, completions, and package docs.

| USE | Executable (bytes) | Installed (MiB) |
| --- | ---: | ---: |
| `-pie -tui` | 28,920,992 | 27.67 |
| `-pie tui` | 31,350,416 | 29.98 |
| `pie -tui` | 31,572,168 | 30.19 |
| `pie tui` | 34,185,912 | 32.69 |

Go vendors dependencies across build tags. The shared compressed vendor
archive measured 2.64 MB after excluding one upstream test fixture
before manifest generation. The 0.1.9 archive measured 2.26 MB.
Use `make test-vendor-artifact` to compare two archives and run the
default suite and tagged CLI and config review tests offline.

Keep the complete website in Git. A separate source archive could omit
the site replays, which accounted for 8.58 MB of a local 11.50 MB gzip
archive of the 0.1.9 source.
