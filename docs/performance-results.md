# Benchmarks

These measurements come from controlled Gentoo workloads. Use them to
compare a specific task. Plan timings exclude downloads and compilation.

## Real-time comparisons

Use **Play together** to start a row. Choose **Plan** to skip the searches.
Each row has shared speed controls and each video has its own full screen
control and transcript. Scripted typing starts together and runs at up to
10 characters per second. Each row presses Enter together. The quicker programs wait at
the prompt. At 1× the time from Enter to output follows each original
recording. Read Bash's `real` lines for elapsed time. Video length includes
typing, reading pauses, and waiting for the other tools.

**Interrupted installs.** In two isolated test roots, a disposable Arise
build called `/inject` kills itself after syncing package two of three,
before the final checkpoint and journal commit. Arise 0.1.5 identifies
the interrupted package and refuses to resume over an active journal.
After previewing and rolling back that operation, it resumes exactly
two packages. The videos show
the [CLI test](../scripts/check-parallel-resume.py) scenario. We also
[verified it across reboots](testing/RESCUE_LAB.md#check-the-package-checkpoint)
in a separate guest. Interrupting just after the finalizing checkpoint
instead leaves recovery paused for inspection, even after rollback.
[Guest console excerpts](evidence/PRECOMMIT_2026-12-17.txt)

**World previews on a damaged system.** Isolated copies of the same
[frozen workstation](audits/FROZEN_WORLD_2026-12-11.md) started with
1,292 installed records. Select **Details** to compare the results.
Portage 3.0.83 reported an invalid `${LLVM_MAJOR}` atom and a slot conflict.
Arise 0.1.5 proposed **142 actions and deferred 13**.
Both ran `-puDN --complete-graph --backtrack=20 @world`. A successful
preview does not establish that the packages will build or install.

**Arise-only repair.** On a fresh copy, `doctor vdb` found 18 invalid
fields across eight packages. We compared the saved plan with a reviewed
copy before applying it. The trusted snapshot at `/mnt` had matching
ebuilds. The repair changed only those 18 metadata files. The result
matched the earlier repair byte for byte. Arise repeated the preview
without invoking emerge. The same 142 actions passed independent validation.
Terminal excerpts omit the workstation's package list.

The database was readable again. The dependency audit went from 27 to
39 findings. Eight parse errors disappeared and 20 Clang requirements
became visible. Rebuild the eight reconstructed packages to recover USE
and ABI bindings. The 145 older build markers are a separate advisory.
[Read the repair guide](rescue.md#repair-installed-dependencies) before
working on your own system.

The full Portage recording log also preserves a separate handoff test.
After Arise 0.1.5 repaired that copy, the original emerge command exited
successfully and listed 131 ebuilds. No packages were installed or removed
in either test. The recovery videos show what each tool could do. Other
tests were running during capture, so use the separate timing trials
below for speed comparisons.

**Search.** Each tool starts three times, once each for Firefox, Chromium,
and Thunderbird. All three returned the same 3, 3, and 4 names respectively,
including masked results. The frozen Gentoo tree is dated November 18, 2026.
It has a different repository selection from the seven-result Firefox
benchmark below. Arise uses an existing index. The programs print different
amounts of detail.

**Planning.** All three proposed the same 41 new package versions on the
[20-choice fixture](../support/frozen_world_portage_test.go). We passed
the same 20 pinned libraries followed by the client to each program.
This order matters. With its default sorting, pkgcore's `pmerge` selected
a conflicting library and failed to resolve the original `@world` request.
The recorded run uses `--disable-resolver-target-sorting`. Arise and
emerge use `--complete-graph --backtrack=100`. The comparison checks
package versions and action types. Order and internal checks can differ.

**How to read the times.** Search and planning show individual warm runs, separate from
the medians on this page. We used Arise 0.1.5, Portage 3.0.83, and
pkgcore 0.12.51 on a Ryzen 7 PRO 4750U with an empty installed database
in isolated roots. Each workload ran once to warm caches and once to
record. We timed process startup through exit, including output, with
no downloads, compilation, or installation.

To repeat, run the [recorder](../site/record_benchmarks.py) inside each
prepared root with its matching index. Supply `search` or `plan` and save
stdout to a JSON file. The [renderer](../site/render_benchmarks.py) reads
the checked-in logs in `site/assets/replays/` and writes silent 60 fps
MP4s and posters using pyte, Pillow, DejaVu Sans Mono, fontconfig, and
FFmpeg. Rendering the recovery log requires no access to the workstation.
The comparison recorder rejects failed commands, duplicate rows, and
mismatched results.

## Administrator effort

Run `make bench-admin` for 13 disposable tasks. They cover a clean install
preview, the OpenMP move with and without a replacement cycle, keyword and mask exceptions,
a USE change, an intermediate upgrade, a replacement cycle, damaged VDB
metadata, an active journal, and a protected configuration update.
The last task combines the three recovery problems. One `doctor health`
call must identify all three, recommend checking the journal first, and
withhold dependency analysis until the installed records are readable.
No package is installed. Policy edits use fixed test data in temporary
roots. To compare with an installed Arise and the two reference tools, run

```sh
python3 -B scripts/bench_admin.py ./arise --baseline /usr/bin/arise --references --json
```

In the OpenMP replay, each workflow ran two previews and reviewed one
policy edit. Each reached the same three packages with zero removals.
The additional evidence increased output size and eliminated separate
lookups in this scripted workflow.

| OpenMP workflow | Diagnostic file reads | Output bytes in one run |
| --- | ---: | ---: |
| 0.1.4 text | 1 | 1,298 |
| 0.1.5 text | 0 | 1,701 |
| 0.1.4 JSON | 2 | 11,656 |
| 0.1.5 JSON | 0 | 12,805 |

The old text named the move. The script read the keyword file to find
the rule. The JSON workflow also read the repository move because it
doesn't interpret warning prose. Both workflows check the original file
again as part of writing. With a replacement cycle, the default can verify
the keyword change. The same fixture under `--strictness=pms` stops before
editing. The separate temporary removal rehearsal also uses PMS ordering.

On the shared text tasks, Arise, Portage 3.0.83-r2, and pkgcore 0.12.51
each needed one clean preview, then two previews and one edit for a
separate testing keyword case. The pkgcore script also read the ebuild
to identify the keyword. The OpenMP fixture is specific to Arise.

Counts exclude setup and indexing. Output bytes include stdout and stderr
and vary with paths and timings. Decisions count scripted review points.
These noninteractive tasks cannot measure time spent thinking, prompts
during a live install, or agent token use. See the
[repair evidence fields](json.md#repair-suggestions).

## Equivalent pretend plans and searches

| December 20 recheck | Arise | pkgcore | emerge |
|---|---:|---:|---:|
| Three searches, 10 names | 108.831 ms | 1037.201 ms | 1771.070 ms |
| Pinned plan, 41 packages | 25.111 ms | 291.054 ms | 2008.426 ms |

These are medians of five rounds after one warm-up, reversing tool order
each round. We timed process startup through exit with output captured by
pipe. For search we summed the three processes in each round before taking
the median. Every round matched the names or new package versions for the
commands above. The [samples](evidence/RECHECK_2026-12-20.json) use
the same builds and inputs as the search and planning videos.
The pinned plan differs from the world request in the older audit.
Run the recorder with `--samples search` or `--samples plan` in the
corresponding prepared root. Discard round zero. Each row lists the
commands' elapsed milliseconds in execution order.

## Set and slot preview checks

On one Gentoo workstation with 1,307 installed slots, the set and slot
branch and 0.1.10 produced the same package actions, slots, repositories,
and USE selections. Both reported verified plans. The timing differences
were small on this host.

| JSON preview | Actions | Wall time, 0.1.10 → branch | Solver | Peak RSS |
| --- | ---: | ---: | ---: | ---: |
| `-puDN @system` | 46 | 726 → 729 ms | 232 → 227 ms | 308 → 301 MiB |
| `-puDN @world` | 105 | 945 → 930 ms | 426 → 408 ms | 324 → 324 MiB |

Each figure is the median of eight runs after one warmup per binary.
Alternate the order, use the same live index and VDB, and set
`GOMAXPROCS=7`. Time `arise --json -puDN @world` and `@system` as separate
processes. Read `.resolution.solver_ns` and use GNU time's `%M` for peak
resident memory in KiB. The moved-keyword task took two previews, one edit,
one decision, and zero manual lookups on both builds.

The [terminal benchmark](../scripts/bench-dashboard.py) runs inside a
disposable root with 128 installed packages. It checks the displayed
action order against the CLI and compares DOT exports at two terminal
sizes. Across six sessions per build, the median key-to-screen time to
go from 65 to 129 builds was 90.8 ms on 0.1.10 and 91.4 ms on the branch
(30 toggles each). Returning to 65 builds took 7.6 and 8.1 ms respectively
(24 resets each). These runs shared the host with other tests.

### How quickly can I try a fix?

Run `python3 -B scripts/bench-dashboard.py --conflicts --runs 6` after
`make build tui`. On the same 128-package fixture, a video player needs a
decoder with an inactive USE flag. The script checks both alternatives
against the JSON results and times the terminal from input to matching
output. It also verifies that undo restores the conflict.

| Action | Median over six sessions |
| --- | ---: |
| Launch the isolated terminal and show the conflict | 144 ms |
| Press `f` to compare two verified alternatives | 29 ms |
| Press Enter to try the one-build alternative | 75 ms |

These December 30 measurements include concurrent test load. In the same
run, adding 64 builds took a median of 104 ms across 30 toggles. These
figures describe preview latency. No packages were built during the
timed interactions.

## Planning a world update

**The development build verified 119 of the 132 actions in the Portage
preview.** This control excluded eight damaged records and hid 24 older
Arise build markers. It differs from the recordings above. There is no
like-for-like speed comparison for the unrestricted request.

The [earlier recheck](evidence/RECHECK_2026-12-17.json) failed ten ordering
checks. Repeated retries selected an additional Rust binary through a
Firefox alternative. The new retry keeps installed providers available
when removal hooks still need them. It resolves the same world and system
requests again and checks the resulting plan independently.

| Replacement cycle | Actions deferred |
| --- | ---: |
| Vim and vim-core | 2 |
| Firefox and its language packs | 2 |
| Qt libraries, tools, translations, and the VLC rebuild | 8 |
| libutf8proc | 1 |

With the eleven affected slots excluded in emerge, the managers agreed
on 118 package versions. Arise also rebuilt Subversion for an outdated
phase environment marker. Hiding only that additional marker in a
disposable control produced identical sets of 118 versions. No removal
check was disabled.

**Staged preview.** On that same 1,284-record control, [arise rescue
cycles](stuck-updates.md#rehearse-a-replacement-cycle) found six old
consumers and five more packages that would lose a dependency. Removing
those 11 in the model yielded all 132 Portage package versions plus a
reinstall of `app-vim/vim-go-1.26`. The 25 existing findings remained.
This compares package versions. The removal order, extra reinstall, and
time without those applications make this a different operation.

**Execution test.** A disposable Firecracker guest ran the
[14-package fixture](../scripts/check-world-cycles.py) with real ebuilds.
Nine consumers checked the provider in the installed database and read
its file in each phase. All 18 removal checks saw version 1, and all nine
incoming checks saw version 2. The world file was unchanged. The next
deep update had zero actions. A separate [recovery rehearsal](testing/RESCUE_LAB.md#rehearsing-an-eleven-package-removal)
tested both interrupted and complete removal of 11 packages on a bootable
guest. The [workstation restart test](testing/RESCUE_LAB.md#resume-a-workstation-upgrade-after-reboot)
compared 241 pending actions across a reboot. The [small server test](testing/TEST_LANES.md#small-server-world-update)
completed all 11 source actions and served a file after reboot.

**Reading the index faster.** Reusing the decoder for matching metadata
schemas reduced median wall time from **2.107 s to 1.766 s** on the
119-action preview. Five pairs alternated execution order after one warm-up
pair. Both builds produced identical ordered actions, warnings, retry
decisions, and validation results. The 25 existing dependency findings
remained unchanged. [Samples and controls](evidence/WORLD_ORDER_2026-12-17.json)
and [original audit](audits/FROZEN_WORLD_2026-12-11.md).

In a separate ten-choice case, both tools selected the same 21 package versions.
Arise needed no retries. Portage needed 30 and stopped at the default limit
of 20. [Conflict test](audits/PORTAGE_RESCUE_2026-12-11.md)

## Checking a damaged workstation

Arise can plan a removal using the installed database alone. That helps
when the repository index is missing. The table compares two development
builds on the same amd64 split-usr OpenRC workstation with 1,293 installed
records and 39 existing dependency findings. Both builds used the same
local keyword correction for a moved package.

| Read-only JSON operation | Before (f5660e8) | After (6c4a031) |
| --- | ---: | ---: |
| `doctor vdb` | 548 ms | 265 ms |
| Preview 11 removals, current index | 1,193 ms | 547 ms |
| Preview the same removals, legacy index | 1,575 ms | 514 ms |
| `-puDN @world`, 226 actions | 1,522 ms | 1,338 ms |
| `rescue cycles`, 11 temporary removals | 2,273 ms | 1,981 ms |
| Preview 242 actions on a copy with those 11 removed and replacements requested | 1,255 ms | 1,057 ms |

[Download the five pairs per operation (CSV)](evidence/workstation-previews.csv).
Each entry is the median of five warm runs after one warmup per build.
We alternated the order within pairs and timed the whole command,
including the isolated launcher. Both static binaries ran with the
same inputs. JSON and diagnostics matched after excluding timing and
allocation counters, including plan and state hashes where present.

Median peak memory for removal previews fell from 373 to 44 MiB with
the current index. The cycle analysis used more memory, rising from
566 to 644 MiB. These are local measurements of planning and inspection.
The [guest tests](testing/RESCUE_LAB.md#rehearsing-an-eleven-package-removal)
cover what happens when applying changes.

## Checking installed state during an update

Arise checks for changes before each package commit and records the
new installed state afterward. It now hashes installed files in parallel
and compares each digest directly. It still reads the file contents, even
if the size and timestamp match. After creating a recovery set, Arise
checks the approved settings and sources again before committing.

| Per-package check and bookkeeping | Before (7141556) | After (4959ad7) |
| --- | ---: | ---: |
| Elapsed | 1,130 ms | 505 ms |
| Allocated | 256 MiB | 183 MiB |

[Six warm pairs (CSV)](evidence/locked-checks.csv) measured one validation
and one state refresh on an unchanged copy of 1,293 installed records
with 242 projected actions. Each sample averages two iterations. The table
reports medians. We alternated the order on a Ryzen 7 PRO 4750U with six
Go workers while a guest was building packages. This measures repeated
checks only. Initial approval, creating backups, building packages, and
writing changes are outside the timer.

To time your own snapshot, put the JSON from `arise --json rescue cycles`
in `cycles.json` at its root. Include the installed database, world file,
Portage configuration, and repositories at their usual paths.

```sh
ARISE_BENCH_ROOT=/path/to/snapshot GOMAXPROCS=6 go test ./cmd/arise -run '^$' -bench '^BenchmarkLockedMutation$' -benchtime=2x
```

## Inspecting a package

`arise --json inspect` reads installed dependencies to find reverse
dependencies. It now opens file lists and repository cache entries only
for the requested package name. A qualified atom also limits the category.
Use `--strict` for a full inventory check.

| Package | Previous median | New median | Previous peak RSS | New peak RSS |
|---|---:|---:|---:|---:|
| sys-libs/zlib | 2,271 ms | 169 ms | 1,033 MiB | 43.7 MiB |
| sys-apps/portage | 2,277 ms | 182 ms | 1,047 MiB | 45.8 MiB |
| sys-fs/zfs-kmod | 2,347 ms | 167 ms | 1,039 MiB | 43.5 MiB |

These December 16, 2026 measurements compare the full scan with the
selected scan using Gentooling `98b31ef` on the same amd64 host.
Its 1,293 installed packages had 173 MiB of file lists. Both binaries
were static Go builds with `GOMAXPROCS=6`. Each query used one warmup
and eight measured runs per binary, alternating which ran first.
The table reports median wall time and median peak resident memory.
Every pair returned identical JSON. Other jobs could run during the test.

To repeat with two builds, alternate their order on each round, record
the elapsed seconds and peak KiB from GNU time and compare stdout.

```sh
pkg=sys-libs/zlib
/usr/bin/time -f '%e %M' ./before --json inspect "$pkg" > before.json || exit 1
/usr/bin/time -f '%e %M' ./after --json inspect "$pkg" > after.json || exit 1
cmp before.json after.json
```

An unqualified `clang` query exposed repeated IUSE declarations.
The previous evaluator rejected the package, so this query has no
comparable timing. The new report included 4 installed versions and
16 repository candidates.

## Explaining USE flags

Warm wall-clock medians on one Gentoo host with Gentoolkit 0.8.1,
December 15, 2026. Each measurement includes process startup and captured
output. Run each command twice to warm caches, then nine times, reversing
the order on alternate rounds.

| Task | Arise | Gentoolkit |
|---|---:|---:|
| Describe the global X flag | 8.7 ms | euse 1,051 ms |
| Explain installed Portage flags | 12.0 ms | equery 329.8 ms |

```sh
arise info --use-desc gentoo X
euse -i -g X
pkg='=sys-apps/portage-3.0.82.2-r1'
arise --verbose installed --uses "$pkg"
equery -C -N uses -f "$pkg"
```

Choose an installed version also present in the tree. Both global lookups
returned the same description. Both package queries agreed on all 14
declared descriptions and matched installed USE. Arise also showed four
implicit flags. Euse reports configuration and equery also calculates
proposed settings, so these timings compare specific lookups with
different amounts of extra work.

## Checking file ownership

Arise validates every installed package record but retains only owners
that could affect the operation. The [fixture](../internal/merge/collision_bench_test.go)
checks one file against 250 packages with 400 paths each and a
`lib -> usr/lib` directory link. No package owns the file.

| Operation | Before | After | Go memory allocated per scan |
|---|---:|---:|---:|
| Check for install collisions | 38.8 ms | 30.9 ms | 37.4 → 14.3 MB |
| Find other owners before removal | 140.8 ms | 26.4 ms | 58.1 → 14.3 MB |

These are scan times only. Both operations read installed metadata.
They exclude fixture setup, payload changes, and journal writes.

```sh
go test ./internal/merge -run '^$' -bench '^Benchmark(CollisionPreflight|RemovalOwners)$' -benchtime=6x -count=7 -benchmem -cpu=1
```

Medians of seven paired samples on a Ryzen 7 PRO 4750U with Go 1.27.5
on Linux amd64. The run alternated build order while other tests ran.
The baseline used `a3b0b98` with the same fixture and its original
removal API, which constructed the full ownership map.

## Ordering package actions

The resolver now uses the same dependency graph to order actions and tell
parallel workers which commits to wait for. It checks whether providers will
be available when a package needs them.

| Actions | Previous median | New median | Go allocations per operation |
|---:|---:|---:|---:|
| 32 | 304 µs | 179 µs | 2,041 → 1,128 |
| 512 | 5.74 ms | 3.42 ms | 31,971 → 17,554 |

[BenchmarkPhaseSchedule](../internal/resolve/phase_order_bench_test.go)
orders and checks synthetic EAPI 8 actions with a runtime dependency chain
and a tree of build dependencies. It excludes repository loading, package
selection, saved plan validation, and all build work. Run it with one Go
execution thread and take the median of five samples.

```sh
go test ./internal/resolve -run '^$' -bench '^BenchmarkPhaseSchedule$' -benchtime=500ms -count=5 -cpu=1
```

Measured on a Ryzen 7 PRO 4750U with Go 1.27.5 on Linux amd64. The same
benchmark ran against `e1b30d1` and `e916c7c` using a Go source overlay
for the earlier resolver.

## Ordering removals

[BenchmarkUnmergeChain](../internal/resolve/phase_order_bench_test.go)
requests a chain of installed EAPI 9 packages in provider-first order.
Each package after the first needs its predecessor at removal time.
Arise must reverse the entire chain. It retries a waiting package when
a possible provider becomes available.

| Packages | Median ordering time | Go allocations per operation |
|---:|---:|---:|
| 32 | 103 µs | 709 |
| 512 | 1.98 ms | 10,826 |
| 2,048 | 9.24 ms | 43,147 |

Five samples on December 15, 2026, with Arise `1fc75f9`, Go 1.27.5
and a Ryzen 7 PRO 4750U on Linux amd64. The graph was already in memory.
Timings exclude reading the installed database, scanning ELF files,
validating the saved plan, and running hooks. All package identities and
positions were checked separately.

```sh
go test ./internal/resolve -run '^$' -bench '^BenchmarkUnmergeChain$' -benchtime=300ms -count=5 -cpu=1
```

## Refreshing the metadata index

Across six repositories with 37,636 versions, a warm `arise index` refresh
fell from **22.34 s to 7.02 s** (3.18×). These are the medians of three
unchanged refreshes per development build on a Ryzen 7 PRO 4750U, with
`GOMAXPROCS=8`, separate indexes, and the same local repositories.

| Build | Three refreshes in seconds |
| --- | --- |
| `eb3eeaa` | 22.119, 22.335, 22.629 |
| `2021343` | 7.024, 6.730, 7.059 |

The package identities matched. The 21 records with changed metadata
all referenced stale eclasses. Fresh Portage output matched Arise on
[18 fields](compatibility/PMS.md#check-cached-metadata) for each one.
For example, the old cache for `dev-util/biodiff-1.2.1-r1` required Rust
1.74.1 or newer. Both managers found a minimum of 1.90.0 on reevaluation.

## Finding packages

These December 11 results use an older build and a different repository set.

| Warm query | Arise | Reference | Other tools |
|---|---:|---:|---|
| Firefox names, 7 packages | 37.7 ms | emerge 797.7 ms | eix 35.7 ms, qsearch 44.6 ms |
| Installed Python matches, 5 versions | 7.9 ms | equery 294.4 ms | |
| Owner of /bin/nano | 120.2 ms | qfile 209.4 ms | |
| Installed versions, 1,292 entries | 11.2 ms | qlist 6.0 ms | |

The same workstation produced matching normalized results. Arise was
faster than emerge for this search. Both eix and qlist beat Arise on their
respective tasks. [Query timings and output hashes](evidence/COMMAND_AUDIT_2026-12-11.json)

## Creating a binary package

Streaming the image into a zstd GPKG reduced allocations for a 64 MiB
sparse file from **188 MB to 20.4 MB** per archive. Creation took 82.3 ms
before and 52.8 ms after. These are medians of three runs with three
iterations each on a Ryzen 7 PRO 4750U, with `GOMAXPROCS=6`. The baseline
was `69e6ad7` with the benchmark added. The file compresses unusually well.
This measures total Go allocations and archive creation time. Peak memory,
compilation, and installation are outside the measurement.

```sh
GOMAXPROCS=6 go test ./internal/binpkg -run '^$' -bench '^BenchmarkGPKGCreation$' -benchtime=3x -count=3
```

## Scheduling source builds

In three pairs of six-package installs, starting the dependency chain
earlier cut median wall time from 16.33 s to 12.17 s. The recipes compiled
C after controlled delays. This compares Arise with its default order.

A separate replay kept two 96 MiB allocations apart while a small package
ran alongside the first. The 160 MiB budget took 10.32 s, versus 12.38 s
serial and 6.70 s with a 512 MiB budget. These budgets guide scheduling
and cannot prevent an out-of-memory failure.

With four shared compiler slots, a staged Make build ran four recipes
alone, shared two each with Ninja, then returned to four. Three runs each
compiled 48 objects. A continuously busy Make build could also retain
slots until late in the build. The test measures overlap. Actual compile times depend on the workload. [Choose job settings](history.md#share-compiler-jobs) or
[reproduce the tests](audits/SMART_JOBS_2026-12-14.md).

## Recovery speed and interruption testing in 0.0.67

An offline Gentoo guest rebooted after the first commit of a 95-action
update. All 94 remaining actions matched the preview. After completion
and another reboot, dependency, installed database, and LLVM checks passed.
Eight existing ELF findings and eight protected configuration updates
remained. Rollback restored 80 predecessors. Fifteen new installations
needed separate review. [Interruption and rollback test](audits/STABILIZATION_0.0.67.md)

Dependency-aware parallel preparation with serialized commits, installed
lifecycle execution, durable journals, and recovery all have separate
failure tests. General Portage execution parity is not claimed.
Read the [compatibility guide](compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
before relying on a repair.
