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

## Packaging measurements

With Go 1.27.5 on amd64, the stripped static binary measured 26.92 MiB
by default and 28.86 MiB with the UI. The default build excludes Bubble
Tea and Lip Gloss. DOT and Mermaid export for depclean uses plain text
in both builds. Interactive editing requires the UI build.

Go vendors dependencies across build tags. The shared compressed vendor
archive measured 2.63 MB after excluding one upstream test fixture
before manifest generation. The previous archive measured 2.26 MB.
Use `make test-vendor-artifact` to compare two archives and run the
default suite and tagged CLI and config review tests offline.

Keep the complete website in Git. A separate source archive could omit
the site replays, which accounted for 8.58 MB of a local 11.50 MB gzip
archive of the 0.1.9 source.
