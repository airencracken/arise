# Terminal dashboard

Run `arise help tui` to check whether your build includes the dashboard.
Try the dashboard in a development checkout with `--pretend` for review only. The default binary
doesn't link the UI. In source ebuilds that offer the `tui` USE flag,
enable it and use `arise` in place of `./arise-tui`.

```sh
make tui
./arise-tui --pretend tui
./arise-tui use --tui wayland
./arise-tui search --tui ffmpeg
./arise-tui overlays --tui
```

The home screen opens immediately. Stay there for a moment to see the
result of `arise doctor health`, including the installed record count
and the first recommended check. Open System health to see the same
findings and available build space. Press `r` to repeat the scan. Leaving home
cancels the check. A failed or incomplete check cannot show Healthy.

## Review pending changes

Try a change without installing anything.

```sh
./arise-tui --pretend search --tui ffmpeg
```

1. Highlight `media-video/ffmpeg`. Press `+` to stage an install, or
   `-` to stage removal of a single installed version. If several versions
   are installed, choose one in [Versions](#choose-a-version) first.
   Repeat the same key to unstage. Each package name has one request.
2. To try a USE edit, press `p` on the package. Search with `/x265`,
   press Enter, and toggle with Space. Press `P` to stage the target
   and its edits together. This replaces the previous request. Compiler
   flags stay experimental. Cycle `c` back to the original setting first.
3. Press `P` to switch between browsing and Pending changes. Check the
   build list, removals, warnings, and how many packages have timing
   data. With several builds, the summary lists up to three of the
   longest estimates. Highlight a package for its own forecast and
   download size. Unknown costs are excluded from the totals.
   Use Tab to scroll details.
4. Quit with `q` to discard unsaved requests. Saved drafts stay on disk.
   For the same experiment without a dashboard, run
   `arise explore media-video/ffmpeg --use=-x265 --plain`.

### Choose a version

Press Enter in Packages. Press `i` in Versions to show installed copies,
including versions that have disappeared from the index. Look for the
slot, repository, and recorded USE flags. On an indexed recipe, `p`
previews the highlighted version and `+` stages it. Use `-` on an
installed row to stage just that version. Selecting a version for an
install does not permanently pin the version in world.

Both builds can preview an exact recipe from the shell. Substitute an
available version and repository from your own index.

```sh
arise --json explore '=media-video/ffmpeg-8.1.4::gentoo' --use=-x265
```

### Find and revise a request

| Key | In Pending changes |
|---|---|
| `/` | Search targets, reasons, USE flags, and warnings. Press Esc to restore the full plan before approval. |
| `n` / `N` | Jump forward or back through warnings, removals, and blocking errors. |
| `e` | Reopen an install or world request with its staged USE flags. Press `P` to save the revision, or Esc to leave it unchanged. |
| `f` | Compare USE fixes for all blocked install and update requests together. |
| `d` | Compare the plan with and without the selected install or update. |
| `w` | Save requests under a new name. Omit `--pretend` to enable saving. |
| `o` | Open a draft. Type a prefix or use the arrow keys, then press Enter. |
| `x` | Drop the selected request. |
| `U` / `Y` | Undo or redo a request change. |
| `r` | Resolve again against the current system. |

### Resolve conflicts together

In a blocked Pending review, clear any search and press `f`. Use `j/k`
to compare the options. Arise tries up to six USE drafts against the
combined request. A verified option shows the changes, build count,
warnings, and which request owns each edit. Removals stay separate.
Blocked trials show cleared, remaining, and new conflicts when the solver
has evidence for them. Only verified options can enter Pending.

Press Enter to try an option. Arise checks the whole queue again before
you can approve anything. Press `U` to undo the entire change or `Y` to
redo it. To leave the requests unchanged, press Esc from the option list.

For a saved draft, run `arise draft preview desktop --fixes`. The text
report shows how to save a separate draft for review. With `--json`,
each entry in `fixes` includes a complete `draft`. The `blocked` entries
are diagnostic only. Neither command writes configuration.

### Save a draft and compare costs

Suppose you want to install Firefox and htop. How much work goes away
if you leave Firefox out? Stage both packages, press `P`, highlight the
Firefox request at the top, and press `d`. Press `P` to return unchanged.

Arise resolves both sets against the current system. Shared dependencies
stay out of the comparison. A changed version or USE configuration appears
under both **No longer built** and **Built instead**. The estimate adds
serial merge times from local history. If any changed build lacks a timing,
Arise shows the known estimates and leaves net time unknown. Separately
requested removals have their own review.

Either build supports the same experiment from the shell.

```sh
arise draft save desktop www-client/firefox sys-process/htop
arise draft list
arise draft show desktop
arise draft preview desktop
arise --json draft preview desktop --without www-client/firefox
```

After an install target you can add `--use 'media-video/ffmpeg:0 -x265'`
for a slot-specific edit. Use `--remove '=category/package-version'` for
a separate removal. Use `@world` for a world update.

Drafts contain requests and USE edits only. Opening one in Pending
replaces the queue after confirmation if necessary. Press `U` to undo.
Each preview checks the current system and requires fresh approval in
Pending before each stage. The CLI draft commands never apply a plan.

Use the same account to save and reopen a draft. Files live in
`$XDG_CONFIG_HOME/arise/drafts/` or `~/.config/arise/drafts/` by default.
Names start with a letter or digit and can include dots, underscores, and
hyphens, up to 64 characters. Choose a new name for each revision.

### What gets applied

On the live system, root can use **A** and then **y** to approve **one
stage** without `--pretend`. Check each new preview before approving it.
Stages commit separately. A later failure leaves earlier changes in place.

| Stage | What changes |
|---|---|
| Save USE settings | Write the displayed slot-specific rules to a new `zzzz-arise-*` file in an existing `/etc/portage/package.use/` directory. Existing files stay intact. If you use a single file, edit it manually. |
| Install | Review the freshly resolved package plan, including dependencies, any required removals, and world selections. Arise checks the plan digest again at execution. |
| Uninstall | Review separately requested removals against the updated installed database. Standalone uninstall keeps world entries. It never runs depclean. |

A blocked plan cannot be applied. Undo and redo only affect uncommitted
requests. If a transaction failed, inspect `arise recover status` first.

**After an interruption**, earlier packages may already be installed.
Pressing `r` creates a fresh plan. To continue from a checkpoint, quit
the dashboard and use the exact path printed by the installer. Concurrent
installs may have different checkpoint files. Resolve any active journal
before proceeding.

```sh
arise --resume-file PATH --pretend --resume
```

Review the remaining packages before repeating the command without
`--pretend`. Separately staged removals stay out of the install checkpoint.
Quitting discards unsaved requests. Stage them again only if still needed.

## Navigate the dashboard

Press `/` to search, Enter to open, Tab to scroll details, and Esc to go
back. Press Ctrl+P or `:` to find a tool or a contextual action. Press `T`
to preview themes with the arrow keys, Enter to keep one for this session,
or Esc to cancel. Press `M` to toggle mouse selection and wheel scrolling.
Use `r` to reload, `?` for help, and `q` to quit.

Use `j/k` for one row, `J/K` for a page, and `g/G` for the first or last row.
Press `Ctrl+D` or `Ctrl+U` for half a page. Use `l` to open an item and `h`
to go back. The sort and theme menus accept the same keys. In search
fields, letters enter text and `Ctrl+U` clears the query.

Press `s` in a list to choose a sort and `S` to reverse it. Select
**Default order** to restore the original order and search ranking.
Sorting changes the display only. Unknown values stay last in both directions.
Refresh with `r` to reread the data and keep your sort.

In Packages, try `i` and sort by **Compile time** for the longest median
compilation recorded by Arise, or **Rebuild ETA** for a forecast from merge
history. **Built** uses the recorded build date. **USE flags** counts
enabled flags, and **CFLAGS** groups identical recorded compiler settings.
For multiple installed versions the list uses the latest build timestamp,
breaking ties by installation counter. The details identify that version.
Open Libraries and sort by **Consumers** to see which libraries have the
most direct users. In Depclean, sort by **Size** to review large candidates.
The plan keeps its original execution order.

At 84 columns or wider, the list and details appear side by side. Narrow
terminals show package, overlay, and profile previews below the list.

| Direct entry | What to try |
|---|---|
| `rescue --tui` | Choose a health check, inspect journals, or open either cleaner. |
| `python-cleaner --tui` | Inspect policy, interpreter problems, rebuild reasons, and proposed stages. No import probes or dependency resolution run. |
| `perl-cleaner --tui` | Inspect the active ABI, rebuild reasons, and leftover paths. No cleanup runs. |
| `commands --tui` | Search paths, names, and owners. Enter opens a unique owner. |
| `libraries --tui` | Enter opens providers and consumers for the selected ABI. Select a package and press `w` to see why it is installed. |
| `use --tui [FLAG or PACKAGE]` | Packages counts installed records declaring the flag. Press Enter to see which were built with it and compare current policy. Use `p` to preview a slot, or `+` and `-` on a flag to compare temporary global settings against `@world`. |
| `search --tui [NAME]` | Press `i` to show installed packages only or return to all matches. Highlight a package for its description, installed version, and indexed recipes. Enter opens individual versions. Preview a build with `p`, or follow an installed package with `w` for dependency paths, `u` for USE flags, `c` for commands, and `L` for libraries. |
| `overlays --tui [FILTER]` | Browse configured repositories, former sources of installed packages, and Gentoo catalog entries. Press `i` to hide catalog-only entries. Enter opens a local repository’s packages, where `i` filters by installed origin. |
| `news --tui` | Start with articles relevant to this system, including read items. Press `i` to show all articles or return to current news. Search titles and bodies. Press `p` on a relevant article for independent migration checks. Arise never runs article text. |
| `profile --tui` | Highlight a profile for changes to USE, defaults, and policy rules. Enter opens the sources. The comparison excludes local overrides and does not predict rebuilds. |
| `alternatives --tui` | Inspect selected links, editor and pager settings, and available tools without running eselect modules. |
| `dispatch-conf --tui` | Open an update, press Tab to expand the diff, and use `n` or `N` to jump between changes. Use Space to include new simple settings and `u` to review the proposed file. |
| `depclean --tui [ATOM]` | Check dependency edges, costs, and retained packages. Press Space to keep a candidate, `u` to clear pins, or `p` to check one package in isolation. |
| `clean --tui` | Inspect storage and preview eligible cleanup by category. |
| `doctor --tui` and `recover --tui` | Review health findings and recommended checks, or inspect the recorded paths of an interrupted operation. |
| `history --tui` | Watch merges, chart past runs, and rank build costs. |

The Overlays page reads the current user’s `eselect-repo/repositories.xml` cache
under `$XDG_CACHE_HOME` (normally `~/.cache`). Press `f` to fetch Gentoo’s
catalog for this session. Browsing works offline and never enables an overlay.
A catalog entry by itself says nothing about whether to trust its contents.

Use `--pretend` before the command to disable writes. On the live
root with the standard configuration, `a` then `y` acknowledges a Gentoo
article. From a focused config draft, `u` then `y` backs up the local file,
runs the normal hooks, installs the selection, and consumes the pending
update, including skipped options. Use the regular `arise dispatch-conf`
for multiple pending versions, existing manual merges, or complex syntax.

## Remote review

Use an existing SSH login on a running host with the terminal build.
Allocate a terminal for the dashboard. Use a normal pipe for JSON.

```sh
ssh -t host 'arise --pretend rescue --tui'
ssh host 'arise --json python-cleaner --check'
ssh host 'arise --json --pretend perl-cleaner --all'
```

The first command opens a review session. The other two work with the
standard build. The remote account needs permission to read the relevant
files. A static binary can help when the system Python is broken. If SSH,
the login shell, or the host itself is unavailable, use a console or rescue
environment. Arise does not start a network service.

## Keep packages during a cleanup preview

Open `arise depclean --tui` without a target. On a proposed removal,
press Space to pin that version. Its dependencies change to **needed**,
including shared libraries known from installed ELF records and providers
protected by a matching recipe. A shared provider stays protected while
any pinned consumer needs it. Space again releases a pin. Press `u` to
clear all pins. Refreshing with `r` starts a fresh preview.

The list updates from the loaded graph. Logical bytes are estimates based
on the original measurements, especially for files with multiple hard
links. The details pane shows the equivalent command for a fresh check.
Use an exact installed version for each `--keep`.

```sh
arise --pretend depclean --keep '=sys-process/htop-3.5.3'
```

Pins apply to that system-wide cleanup only. They leave world unchanged.
The dashboard cannot authorize cleanup. Review the fresh CLI preview
and repeat the same pins for any approved removal.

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
| `b` | Show or hide the cost of toggling the highlighted flag |
| `f` | Compare verified USE fixes for a blocked preview |
| `v` | Compare keywords across versions of the requested package |
| Tab | Switch between USE and the scrollable plan |
| `u`, `y`, `r` | Undo, redo, or reset |
| `c` | Cycle a proposed optimization option to append to CFLAGS |
| `J/K`, `g/G` | Page through the active pane or jump to its first or last row |
| `D`, `m` | Exit and print DOT or Mermaid for a verified build plan |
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

The standard build supports `--plain`, `--json`, and `--graph`. Repeat `--use` to combine choices.
JSON includes the original and edited actions. A blocked result has a
`problem` and no comparison. Graph arrows run from prerequisite to
dependent build. Graphs omit already satisfied dependencies, include
cycle ordering, and are unavailable for plans with removals.

```sh
arise explore media-video/ffmpeg --use=-x265 --plain
arise --json explore @world --use=media-video/ffmpeg:0:-x265
arise explore media-video/ffmpeg --use=-x265 --graph dot > plan.dot
arise explore media-video/ffmpeg --graph mermaid > plan.mmd
```

### Preview flag costs

Press `b`, then pause on a flag. The preview shows what enabling or
disabling it would change compared with your **current draft**. Signed
numbers beside visited flags show the change in build count. A dropped
build leaves the installed package alone. Removals appear separately.

Press Space to try the change. The most recent verified trial can be
toggled both ways immediately. Other comparisons refresh as you browse
the new draft. Profile locks prevent trials. A blocked trial leaves
the current draft untouched.

```sh
arise explore media-video/ffmpeg --cost x264 --cost x265
arise --json explore media-video/ffmpeg --use=-x265 --cost x264
arise --json explore @world --cost media-video/ffmpeg:0:x265
```

Repeated `--cost` options run independent trials. Use `--use` for edits
shared by all trials. For `@world`, name a package in the original plan.
Use the slot to distinguish versions. JSON includes the baseline, each
trial's replayable `use_args`, the resulting preview, and a signed `delta`.

Downloads reflect cached files. Serial merge time uses package history,
so it cannot predict how a flag changes the compile time of a single
package. Missing coverage gives `unknown` for that metric (`null` in
JSON). Blocked or deferred plans have no cost delta.

### Compare conflict fixes

If a feature requires a disabled dependency flag, press `f`. Use `j/k`
to compare enabling the dependency flag with disabling the requesting
feature when both work. Press Enter to try a draft, then `u` to undo.
Esc cancels the search. Arise checks up to six distinct drafts on demand,
including REQUIRED_USE alternatives. When neither provider edits nor
requester edits solve the conflicts together, Arise tries a mix of both.
The search is bounded. Each offered plan passes independent
validation without removals, downgrades, or deferred updates. An empty
list can mean the conflict needs changes outside the original flag list.

```sh
arise explore @world --fixes
arise --json explore media-video/ffmpeg --use=-x265 --fixes
```

JSON reports `checked`, `limited`, and `fixes`. Each fix includes its
`changes` and the complete `use_args` to replay with the same target.

### Compare keywords

The package details pane shows keyword changes as you browse. For trials,
open a package in Explore and press `v`. Move with `j/k` to see keywords
added or removed since the previous indexed version in the same repository
and slot. For an eligible testing recipe, press Space to preview accepting
`~ARCH` on that exact version. Press Space again to restore the original
preview or Esc to return. Existing USE edits apply to both plans. Arise
keeps masks and dependency keyword policy in effect. The solver may still
select another version. The trial never enters Pending or writes a file.

```sh
arise explore media-video/ffmpeg --keywords
arise --json explore media-video/ffmpeg --keywords
# Substitute an exact recipe with a trial_keyword from the list.
arise explore media-video/ffmpeg --keyword '=media-video/ffmpeg-9.1::gentoo'
```

Run `make test-tui` for the tagged CLI and config review tests. Use
`make test-explore` on Gentoo with Bubblewrap and Python 3.11 or newer
to compare USE edits with fresh previews in a disposable root. It drives
the terminal to check package and profile previews, news acknowledgement,
a read-only draft, a selective merge, both archived files, and separate
USE, install, and uninstall approvals. A two-slot fixture checks that
removing the older version preserves the newer version and its files.
The [interruption rehearsal](testing/RESCUE_LAB.md#resume-a-dashboard-install)
also checks stale approvals, CLI resume, and the reopened dashboard.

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
`ember`, `iris`, `paper` (light), `fjord`, `grove`, `neon`, `linen` (light), and `mono`. To choose a
starting palette, run `ARISE_TUI_THEME=iris ./arise-tui history --tui`.
The palette respects `NO_COLOR` and `--color=n`.

Press `b` for the [merge time dashboard](history.md#watch-merges-and-compare-build-times).
Press Esc to go back one screen.
