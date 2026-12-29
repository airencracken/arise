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

## System dashboard

Build the optional Bubble Tea prototype from source. The default binary
doesn't link the UI. In source ebuilds that offer the `tui` USE flag,
enable it and use `arise` in place of `./arise-tui`.

```sh
make tui
./arise-tui --pretend tui
./arise-tui use --tui wayland
./arise-tui search --tui ffmpeg
./arise-tui overlays --tui
```

Press `/` to search, Enter to open, Tab to scroll details, and Esc to go
back. Use `r` to reload, `?` for help, `t` for themes, and `q` to quit.
At 84 columns or wider, the list and details appear side by side. Narrow
terminals show package, overlay, and profile previews below the list.

| Direct entry | What to try |
|---|---|
| `use --tui [FLAG or PACKAGE]` | Packages counts installed records declaring the flag. Press Enter to see which were built with it and compare current policy. Use `p` to preview a slot, or `+` and `-` on a flag to compare temporary global settings against `@world`. |
| `search --tui [NAME]` | Press `i` to show installed packages only or return to all matches. Highlight a package for its description, installed version, and indexed recipes. Enter opens individual versions. Preview a build with `p`, or follow an installed package with `w` for dependency paths and `u` for USE flags. |
| `overlays --tui [FILTER]` | Browse configured repositories, former sources of installed packages, and Gentoo catalog entries. Press `i` to hide catalog-only entries. Enter opens a local repository’s packages, where `i` filters by installed origin. |
| `news --tui` | Search titles and bodies. Press `p` on a relevant article for independent migration checks. Arise never runs article text. |
| `profile --tui` | Highlight a profile for changes to USE, defaults, and policy rules. Enter opens the sources. The comparison excludes local overrides and does not predict rebuilds. |
| `alternatives --tui` | Inspect selected links, editor and pager settings, and available tools without running eselect modules. |
| `dispatch-conf --tui` | Open an update, press Tab to expand the diff, and use `n` or `N` to jump between changes. Use Space to include new simple settings and `u` to review the proposed file. |
| `depclean --tui [ATOM]` | Check dependency edges, costs, and retained packages. Press `p` to check one package in isolation. |
| `clean --tui` | Inspect storage and preview eligible cleanup by category. |
| `doctor --tui` and `recover --tui` | Review health findings and recommended checks, or inspect the recorded paths of an interrupted operation. |
| `history --tui` | Watch merges, chart past runs, and rank build costs. |

The Overlays page reads the current user’s `eselect-repo/repositories.xml` cache
under `$XDG_CACHE_HOME` (normally `~/.cache`). Press `f` to fetch Gentoo’s
catalog for this session. Browsing works offline and never enables an overlay.
A catalog entry by itself says nothing about whether to trust its contents.

The dashboard never installs, removes, or rolls back packages. Use
`--pretend` before the command to disable both write actions. On the live
root with the standard configuration, `a` then `y` acknowledges a Gentoo
article. From a focused config draft, `u` then `y` backs up the local file,
runs the normal hooks, installs the selection, and consumes the pending
update, including skipped options. Use the regular `arise dispatch-conf`
for multiple pending versions, existing manual merges, or complex syntax.

## Try the read-only plan explorer

```sh
./arise-tui explore media-video/ffmpeg
./arise-tui explore @world
```

Type `/x265`, press Enter, then Space. Compare the original plan with the
preview. A dropped build leaves the plan. An unmerge removes an installed
package. Download and serial merge estimates count only known costs. The
fractions show coverage. The footer compares costs only when both
plans have complete data for that metric. Build times depend on readable
merge history.

| Key | Action |
|---|---|
| `?` | Show shortcuts without interrupting the current solve |
| `/` | Find a flag, package, or phrase in a USE description |
| Up / Down, Enter, Esc | Cycle matches, accept, or return to the original row |
| `n` / `N` | Jump to the next or previous match after accepting |
| `h` / `l`, `j` / `k` | Switch packages and move between flags |
| Space | Toggle a flag unless the profile locks it |
| Tab | Switch between USE and the scrollable plan |
| `u`, `y`, `r` | Undo, redo, or reset |
| `c` | Cycle a proposed optimization option to append to CFLAGS |
| `g`, `m` | Exit and print DOT or Mermaid for a verified build plan |
| `q` | Discard the session |

Editable flags come first. Profile locks remain visible and searchable.
The selected flag shows its original state, proposed state, and description
when the repository supplies one. Try searching for `HEVC` to find an
encoder without knowing its flag name. Paste text after `/` and use
Ctrl+U to clear the search.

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

Run `make test-tui` for the tagged CLI and config review tests. Use
`make test-explore` on Gentoo with Bubblewrap and Python 3.11 or newer
to compare USE edits with fresh previews in a disposable root. It drives
the terminal to check package and profile previews, news acknowledgement,
a read-only draft, a selective merge, and both archived files.

## Watch a build

In another terminal, run `./arise-tui history --tui`. Use Tab to switch
between active merges and recent completions. Use j and k to move, Home
to return to the top, and q to quit. To follow one package and see how
many comparable builds finished in the next 15 minutes, run

```sh
./arise-tui history current --tui --within 15m clang
```

The monitor checks open build logs after each two-second pause. The bar
compares elapsed time with the historical median. It cannot measure
compiler progress. Past the median, the monitor shows how much longer
previous runs took at that point, if any. Host load covers the whole
machine. Use `arise --json history current` for a single sample.

Select a job or completion and press Enter to chart that package across
versions. The chart uses the same repository, root, and history filters.
The trend runs from oldest to newest. Rows show the newest runs first,
with durations scaled to the longest run. A gap means timing data is
missing. Press Esc or Enter to return.

Press `t` in the explorer or monitor to cycle through `tide` (default),
`ember`, `iris`, `paper` (light background), and `mono`. To choose a
starting palette, run `ARISE_TUI_THEME=iris ./arise-tui history --tui`.
The palette respects `NO_COLOR` and `--color=n`.

Press `b` for the [merge time dashboard](../history.md#watch-merges-and-compare-build-times).
Press Esc to go back one screen.

## Packaging measurements

With Go 1.27.5 on amd64, the stripped static binary measured 26.76 MiB
by default and 28.68 MiB with the UI. The default build excludes Bubble
Tea and Lip Gloss. DOT and Mermaid export for depclean uses plain text
in both builds. The explorer requires the UI build.

Go vendors dependencies across build tags. The shared compressed vendor
archive measured 2.63 MB after excluding one upstream test fixture
before manifest generation. The previous archive measured 2.26 MB.
Use `make test-vendor-artifact` to compare two archives and run the
default suite and tagged CLI and config review tests offline.

Keep the complete website in Git. A separate source archive could omit
the site replays, which accounted for 8.58 MB of a local 11.50 MB gzip
archive of the 0.1.9 source.
