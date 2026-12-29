# History and timing

`arise history` reads Portage-compatible merge logs without opening the package
index or changing installed state. It uses `/var/log/emerge.log` by default,
respecting the global `--emerge-log` option. The log must be readable.

```sh
arise history
arise history firefox
arise history --since 7d --kind merge
arise history stats firefox
arise history stats --since 2026-10-01 --until 2026-10-27 'dev-lang/*'
arise history incomplete
arise history --log /var/log/emerge.log.1.gz --log /var/log/emerge.log --utc
arise history --json --limit 0
arise --show-estimates -pvuDN @world
arise --show-estimates --jobs 4 -avuDN @world
```

Put history options before package filters. Filters match a package name,
category/package, exact CPV, or quoted shell glob. Multiple filters are ORed.
`list` is the default mode; `stats` sorts package/action/repository/root groups
by total work, and `incomplete` shows unfinished or interrupted actions.
The default limit is 20 rows; `--limit 0` displays all matching rows.
Statistics use all matches before the display limit is applied.

Each entry shows when the action started and how long it took. For example,
`arise history firefox` can show a merge that lasted 3,921 seconds.

```text
  2026-10-27 14:54:00  www-client/firefox-153.6.0::gentoo
       merge time: 1 hour, 5 minutes and 21 seconds
```

`arise history stats firefox` shows the same duration as `1h 05m 21s`.
It reports completed runs, timed samples, median, average, p90, and total
work. The median averages the two middle samples for even counts. The p90
uses the nearest-rank method. Text rounds to the nearest second. JSON
retains fractional seconds for the median and average. Total work adds
package durations, so overlapping builds count toward it separately.
Groups never combine explicitly different repositories or installation roots.

Dates are local unless `--utc` is selected. `--since` is inclusive and `--until`
is exclusive for RFC3339 timestamps. A date-only `--until` includes that whole
calendar day. `today`, `yesterday`, positive Go durations such as `12h`, and
calendar-day/week offsets such as `7d` or `2w` are also accepted. Filtering uses
the start time, or the completion time when the start is missing.

Repeat `--log` to combine plain, gzip, and bzip2 files. Overlapping records are
deduplicated and timestamp ordered. NUL-padded recoverable records and malformed
recognized records are counted in the report. Read, decompression, and oversized
line failures return an error without a partial report. Missing starts retain
the successful event with unknown duration. Interrupted attempts never become
successful timing samples. An unfinished log entry does not prove a process
is still running; inspect the live process or the active Arise display instead.
Portage logs have no per-process identity, so genuinely concurrent independent
package-manager invocations cannot always be distinguished from these records.
New Arise removals emit standard Portage unmerge records for external readers;
the history command also accepts records emitted by older Arise versions.

`--json` emits the [arise.history.v1 schema](schemas/history-v1.schema.json).
JSON and automatically redirected output are uncolored. Text honors the global
`--color=auto|y|n` policy. Exit codes are 0 for a successful query (including no
matches), 1 for read/output failures, and 2 for invalid arguments.

## Watch merges and compare build times

Use the optional `tui` source build in a terminal with access to the merge log.
For a local checkout, run `make tui` and substitute `./arise-tui` for `arise`.

```sh
arise history --tui
ARISE_TUI_THEME=iris arise history --tui --within 15m clang firefox
```

The monitor refreshes every two seconds. Its live bar compares elapsed time
with the median of previous runs. A restricted view of `/proc` can hide
active builds. The recent list scales its bars to the longest visible merge.

| Key | What it does |
| --- | --- |
| ? | Show shortcuts while monitoring continues |
| / | Find a completed version or a package in the ranking |
| Up / Down, Enter, Esc | Preview matches, accept a selection, or cancel the search |
| Tab, j/k, Home | Change panes, move through rows, or jump to the top |
| b | See where merge time went, ranked by package |
| h/l | Choose 7, 30, or 90 local calendar days, or the entire log |
| s | Rank by total or median time. The bars still show share of total time |
| Enter | Chart the selected package across versions in the same root and repository |
| t | Cycle through tide, ember, iris, paper (light), fjord, grove, neon, linen (light), and mono |
| Esc, q | Go back one screen or quit |

Try `b`, type `/firefox`, and press Enter to select Firefox. Press Enter
again for its timing chart. Searching leaves the totals and date range
intact. On wide terminals, the ranking also shows the selected package’s
recent versions, mean, median, and 90th percentile beside the table.

The time view counts each completed merge on its finish date. The initial
range is 30 days, or all history for an older log. Parallel jobs overlap,
so the sum can exceed elapsed wall time. Missing timings count toward
completions only. Press Enter from the ranking to keep its time range
while comparing versions. The trend reads from oldest to newest.

## Review world selections

`arise audit world` shows installed world selections with no recorded consumers.
It runs on demand and never records which programs you launch. Start with
`review` for a shortlist or `indirect` for applications with costly dependencies.

```sh
arise audit world --sort review
arise audit world --sort rebuild --since 90d
arise audit world --sort compile
arise audit world --sort indirect
arise audit world --since 90d --exclude firefox,gcc,clang,rust,glibc
arise audit world --sort size --limit 5
arise --verbose audit world 'games-*/*'
arise --json audit world --sort deps --limit 0
```

The default ranks ten selections by total recorded merge time over 180 days.
`--sort indirect` ranks only the dependency portion. `--sort deps` ranks by
exclusive dependency count. `--sort size` measures logical regular file sizes
for all matching groups, counting hard links once per group. Other rankings
measure only the displayed groups, except `review` which needs every size.
A star marks a partial size.

`--sort review` counts one reason each for at least 1 GiB, at least 15 minutes
of typical compile or rebuild work, and zero recorded direct dependencies.
A selection that depends on shared libraries can have zero exclusive
dependencies and still have direct dependencies. Groups with more reasons
come first, with larger groups first on ties. If you no longer need a
selection, run its suggested `arise simulate --remove` check. Review any
system role, local scripts, services, and consumers outside the package
database before deciding to remove it.

`--sort rebuild` sums one median whole merge per package, preferring the
installed version. `--sort compile` sums median `src_compile` wall times for
the exact installed versions. Phase time can include jobserver waits.
Each estimate includes exclusive dependencies once. Fractions such as
`2/5` show partial coverage. Parallel work can overlap. The audit never
adds compilation time to the whole merge.

New Arise source installations record `compile_ms` on package completion in
the private transaction log. Older logs have no phase breakdown. Inspect
individual measurements with `arise --verbose history transactions`.
Use `arise history transactions --since 30d clang` to see the merge
type and duration for each completed package in matching runs. Earlier
records without a merge type retain their original display.
For rotated transaction logs, repeat `--transaction-log FILE` oldest first.
Supplying `--log FILE` disables implicit transaction history so a copied
merge log won't be combined with this machine's measurements.

Arise follows installed build and runtime dependencies, active alternatives,
and recorded ELF consumers. It counts a dependency only when every recorded
consumer belongs to the same group. Shared packages, other world selections,
profile system packages, and dependency cycles stay out of that count.
Filters change the display without changing ownership. Put options before
names or quoted globs. Use `--verbose` to inspect the group.

Time includes successful merges, including binary installs. A `Timed` value
of `2/5` means only two packages in the group had timings. When a package has
multiple installed versions, only exact version matches count. Otherwise
older versions of the same package count too. Repeat `--log FILE` oldest
first for rotated logs. With no usable timings for the requested ranking,
Arise falls back to dependency count. An unreadable explicit `--log` fails.

These figures describe historical work and current files. They cannot
establish whether you still need a package or how much a removal would save.
Check `arise maintain world --check` separately for stale world entries.

## Compare an update plan

Run `arise audit plan` before a deep update. It previews `-uDN @world`
and checks the local binary cache. Supply a category-qualified atom to
focus on one update and its dependencies. No packages or settings change.

```sh
arise audit plan
arise --verbose audit plan dev-lang/python
arise --jobs 4 --binpkg-require-signature \
  --binpkg-trusted-keyring /etc/portage/trusted.gpg \
  audit plan --binhost configured --inspect --download-mbps 100 @world
```

Use a keyring you trust and your sustained download rate. Add `--binaries`
to compare independent local builds alongside a host. A hosted index alone
can identify candidates. A switch requires a complete cached build or signed
metadata. `--inspect` discloses matching package paths to the host. It skips
the package image. Check [binary inspection](#inspect-compiler-settings-on-a-binhost)
for the trust and network details.

Arise checks the planned version, slot, repository, EAPI, enabled USE, and
configured build settings. A changed or missing configured value keeps the
package on source. Arise solves the update again with just the proposed
binaries and validates the resulting dependencies. The report excludes
deferred updates and flags any build dependencies that drop out. A general
`--getbinpkg` install can choose other builds. Review its preview separately.

**Package time saved** adds up faster installs after transfer. **Elapsed
time** accounts for dependencies, the job limit, and downloads before
builds start. With parallel jobs, switching a package can lengthen the
update even if that package installs faster. Elapsed time needs a source
estimate for every action and no removals. Both figures exclude verification,
network overhead, and changes in machine load.

Savings require source and binary observations for the same version and
repository. If the target lacks paired timings, Arise can use the version
being replaced in the same slot and repository. The report names that
version. Supply `--transaction-log FILE` and `--since 90d` to choose the
history window. A plain `--log FILE` can mix source and binary merges and
provides context only. Pass both logs together to use both.

## Compare binary packages

Use `audit binary` for any installed package, including shared toolchains.
Use the same options with `audit world` to compare the displayed selections
and individual exclusive dependencies that take at least 15 minutes.
Both commands stay offline unless you supply `--binhost`.

```sh
arise audit binary firefox
arise audit binary --binaries --binhost configured firefox gcc clang
arise audit world --sort review --binhost configured
# Example for the Gentoo amd64 23.0 x86-64 host
host=https://distfiles.gentoo.org/releases/amd64/binpackages/23.0/x86-64
arise audit binary --binhost "$host" firefox
```

`audit binary` defaults to the local package cache. `--binhost configured`
uses `PORTAGE_BINHOST` from make.conf. You can repeat `--binhost` with HTTPS
base URLs. Add `--binaries` to compare independent local builds too. Arise reads each hosted
`Packages` index once and matches names locally. By default it sends no
package names and downloads no package archives.

If the selected archive is already at the path advertised by the host,
Arise checks the entire file against the index and your signature policy.
A match supplies the build settings locally, even without `--inspect`.
The audit retains the host name and suggests `--usepkgonly` for a compatible
cached build. A digest match alone does not establish who signed the package.

Each source shows one same-slot build at the installed version or newer.
Arise prefers candidates that pass its metadata checks, then fewer enabled
USE differences, then newer versions and build times. `+flag` means the
binary enables the flag and `-flag` means it drops it. Check the version too,
as flags can change between versions.

For CHOST, ABI, CFLAGS, CXXFLAGS, LDFLAGS, and RUSTFLAGS, Arise compares
recorded installed fields or, when absent, current package configuration.
The output labels that fallback. A missing binary field stays unknown.
The audit never runs saved shell environments. Hosted indexes may omit compiler
flags entirely. An advertised candidate still needs dependency resolution,
signature checks, and archive verification. A lifecycle blocker means
Arise cannot currently use that build under the selected policy.

To include signed Portage GPKGs with package hooks in your comparison, use
the same trust settings you would use for installation.

```sh
arise --binpkg-require-signature --binpkg-trusted-keyring /etc/portage/trusted.gpg \
  audit binary --binhost configured firefox clang
```

Suggested previews keep those settings and the selected local cache path.
An index match cannot prove the archive is signed or that its saved
environment is usable. Arise verifies both before running package hooks.

### Inspect compiler settings on a binhost

When the index lacks compiler flags, request the selected packages’ signed
metadata. Supply a keyring you trust and an optional download rate in Mbps.

```sh
arise --binpkg-require-signature --binpkg-trusted-keyring /etc/portage/trusted.gpg \
  audit binary --binhost configured --inspect --download-mbps 100 clang firefox
```

For uncached packages, `--inspect` reveals the selected archive paths to the host. It uses HTTPS
byte ranges to read GPKG headers, metadata, and the signed Manifest. It checks
the metadata digest and identity against the index. It skips the image, runs
no package code, and leaves the cache alone. A host without range support,
an unsupported archive, or a failed check stops inspection. Omit `--inspect`
to return to index comparison. Installation still verifies the full archive.

Both audits report measured compile times and merge history when available.
Use `--since 90d`, `--log FILE`, and `--transaction-log FILE` to select
history. With an explicit merge log, provide the matching transaction log
to include Arise measurements. The default window is 180 days.

New Arise transactions distinguish source and binary merges. A time saving
requires both kinds of completed observations for the same installed version
and repository, matching enabled USE, and no reported blocker. Only builds
that need downloading require `--download-mbps`. Arise subtracts the median binary
install and estimated transfer from the median source merge. Arise fetches
and checks hosted archives before starting the binary install timer.
The transfer estimate uses the advertised archive size and excludes
network overhead and verification time.

When a download is needed and the binary install is quicker, the audit shows the break-even
download speed even without `--download-mbps`. For example, a 12.5 MB
archive and a 10-second advantage before transfer break even at 10 Mbps.
At 20 Mbps the download takes 5 seconds, leaving 5 seconds saved.
Use the sustained speed you see from that host.

Different machines, flags, and concurrent work can change actual times.
Older merge logs may mix sources and binaries. They supply context only.

Add `--json` for per-setting comparison status, verification scope,
sample counts, timing estimates, and advice. Missing savings mean there is
insufficient evidence for a comparison.

## Choose the output

Use `--format compact` for one line per event. For a custom layout,
quote the pattern so your shell passes the angle brackets to Arise.

```sh
arise history --format compact firefox
arise history --format '<date>  <compact>  <atom>' firefox
arise history --format '<end> >>> <atom>\n       <kind> time: <duration>' firefox
arise history stats --format '<package>\t<samples>\t<median>\t<total>'
```

| Mode | Fields |
| --- | --- |
| All | `<kind>`, `<package>`, `<repo>`, `<root>` |
| List and incomplete | `<date>`, `<start>`, `<end>`, `<subject>`, `<atom>`, `<cpv>`, `<status>` |
| Event duration | `<duration>` in words, `<compact>` as `1h 05m 21s`, or `<seconds>` as `3921` |
| Stats | `<runs>`, `<samples>`, `<incomplete>`, `<median>`, `<average>`, `<p90>`, `<total>` |

`<date>` uses the same timestamp as the date filters. Use `<end>` for
completion times. `<atom>` includes the version and repository when known.
`<subject>` also includes any alternate root and unfinished status.
Missing timestamps and raw seconds are empty. Missing durations read
`unknown`. Stats count completed runs and timed samples separately.

Arise prints only matching records, without colors or headings. Each
record ends with a newline. Use `\t` for a tab, `\n` for a line break,
`\\` for a backslash, and `<<` for a literal `<`. Use `--json` separately
when a script needs structured data.

## Save your preferred formats

Put the settings you want in `~/.config/arise/arise.conf`. If you set
`XDG_CONFIG_HOME`, use `$XDG_CONFIG_HOME/arise/arise.conf` instead.

```ini
# One line per event, separate layouts for unfinished actions and statistics
history.format = compact
history.incomplete.format = <date>  <status>  <atom>
history.stats.format = <package>\t<samples>\t<median>\t<total>
```

For a genlop-style view with the completion time, replace the first
setting with this line.

```ini
history.format = <end> >>> <atom>\n       <kind> time: <duration>
```

Each mode uses its own key. Arise checks your file first, then
`/etc/arise/arise.conf` under the active Prefix, then the built-in layout.
Use `default` as a value to override a system preference. Use each key
once per file. Write patterns without shell quotes. Lines beginning with
`#` are comments. Arise never runs commands or expands shell variables.

Run `arise config show history.format` to find the file and line that
selected your layout. Use `arise config show` to inspect all modes.

An explicit `--format` or `--json` skips saved formats. To see the built-in
layout for one run, use `arise history --format default firefox`.

## Check a running merge

Open another terminal during an Arise or Portage
merge. No special flag is needed when starting the upgrade.

```sh
arise history current
arise history -c clang
arise history -c --details clang
arise history current --within 15m
arise --json history current
```

Arise matches unfinished entries in `emerge.log` to writable build logs
visible through Linux `/proc`. It shows each confirmed package, queue
position, elapsed time, and estimated time left **for that package**.
Restricted process access, disabled build logs, and gaps between phases
can hide a running job. Use `arise history incomplete` to inspect unmatched
starts. They may also come from an interrupted run.

The estimate subtracts elapsed time from the median of successful merges,
preferring the same version. Check the sample count and range before
relying on it. The range covers observed **total** times. Once the median
has passed, Arise shows that explicitly. Missing samples give no ETA.

### How much longer could this take?

Add `--details` to see the mean, median, mode, median absolute deviation,
and 90th percentile of total build times. The mode requires a unique
most frequent duration, repeated to the second. The median absolute
deviation measures a typical distance from the median. It can be small
even when an occasional build takes hours longer.

Arise also looks at **only the runs still going at the current elapsed
time**. It reports their median and 90th percentile of time left. The
90th percentile uses the nearest rank, so for fewer than ten runs it
equals the longest observation. With one run Arise reports just that
observation. Once the current run reaches the longest recorded time,
there is no historical estimate left.

Use `--within 25m` to include details and count how many of those runs
finished in the next 25 minutes. For example, consider eight 50-minute
builds, one 20-minute build, and one five-hour build. After 26 minutes
the 20-minute build has already finished. Arise reports **8 of 9**
finished within the next 25 minutes. That fraction describes the sample.
Compiler flags, hardware, and competing jobs can change the outcome.
The headline ETA still uses the original median across all ten builds.

### Why the estimates differ

Run `python3 -B scripts/compare-current.py ./arise` with genlop and qlop
installed. The [fixture](../scripts/compare-current.py) supplies identical
synthetic Clang timings and a ten-minute elapsed time. It simulates the
process listing genlop expects. These are estimates, without a measured
completion time to score them against.

| Previous total times | Arise remaining | genlop -c | qlop -r |
| --- | ---: | ---: | ---: |
| Ten runs of 50 minutes | 40 min | 40 min | 40 min |
| Nine runs of 50 minutes, then one of 5 hours | 40 min | 40 min | 97 min |
| Eight runs of 50 minutes, then 20 minutes and 5 hours | 40 min | 71 min | 95 min |
| 800, 1,200, 2,000, 3,600, and 4,500 seconds | 23 min | 30 min | 35 min |

Arise uses the median. In the two rows with a five-hour build, it stays
at 50 minutes. The other tools handle that build differently.

- **qlop -r (portage-utils 0.97.1)** adds one-seventh of the gap between
  the mean and the longest run to the mean. In the second row that gives
  `75 + (300 − 75) / 7` minutes in total, or about 97 minutes left.
  Once that estimate passes, qlop switches to the longest run.
- **genlop -c (0.30.12)** averages up to ten recent runs. With ten it
  sorts the durations in seconds as strings and drops the first and last.
  In the third row `18000` sorts between `1200` and `3000`. That keeps
  the five-hour run and drops a 50-minute run, leaving about 71 minutes.

## Estimates

Save `install.show-estimates = true` or `install.smart-jobs = true` in
`~/.config/arise/arise.conf` to enable either option by default.
Use `--show-estimates=false` or `--smart-jobs=false` for a single run.

`--show-estimates` is opt-in. It prefers successful timings for the same CPV,
then falls back to the same package. It excludes known different roots and
repositories, incomplete attempts, zero durations, and durations of seven days
or longer. Repository identity is unknown in many existing Portage records.
Binary-install estimates are unavailable rather than borrowing source-build
durations. These logs do not reliably record USE, toolchain, hardware, or cache
compatibility; the report discloses that limitation.

The plan shows total package work separately from modeled elapsed time, with
history coverage and the dependency chain length. The model follows the exact
planned prerequisite graph and an ordered queue with up to the configured job
count. Unknown tasks contribute no invented duration and make the estimate
partial. Load, temporary-space admission, serialized merges, and contention can
make actual execution longer than the model; removal time is not included.

During execution, the display updates elapsed time, active jobs, historical
coverage, estimated remaining time, and approximate finish time. Active-package
elapsed time uses Go's monotonic clock. When a package exceeds its estimate,
remaining time becomes unknown rather than reporting a negative value or an
unjustified zero. Interactive terminals refresh every five seconds; redirected
logs update on actual package events and do not receive timer spam.

Use `--show-estimates` alone to see timings without changing job order.

## Parallel build order

```sh
arise --pretend --jobs=2 --smart-jobs --show-estimates --update --deep @world
```

Read the **Build queue** line. Elapsed time is when the last package finishes.
Mean finish time averages the time from starting the queue until each package
finishes. For example, if two workers can finish four packages in nine minutes
either way, starting the two one-minute packages first makes them available
seven minutes sooner than starting both eight-minute packages first.

With `--smart-jobs`, Arise simulates plan order, longest remaining dependency
chain first, and shortest build first. It minimizes modeled elapsed time,
then mean finish time. A tie with plan order keeps that order. For this
comparison alone, missing times use the median of measured actions in the
plan. The ETA still shows partial coverage. Check the history count before
relying on a prediction. This model cannot predict compiler contention.

The default stays in plan order. Smart jobs keeps plan priority if timing
history is unavailable. Blocker removals and single-worker plans keep the
original queue. Prerequisites, load and disk checks, serialized commits, and
compiler settings still apply.

## Memory and CPU budgets

```sh
arise --pretend --verbose --smart-jobs --jobs=4 --jobs-memory-mib=8192 --jobs-cpus=6 --update --deep @world
```

This example allows up to four packages at once and budgets 8 GiB and six
CPUs across them. Omit either budget or use zero for automatic sizing. The
memory default is 75% of the smaller of physical RAM and any visible cgroup
v2 memory limit. CPU capacity defaults to the Go runtime's GOMAXPROCS.
Leave extra room for other workloads on a busy machine.

Read **Build budget** for the effective limits and sample count. With
`--verbose`, each measured package shows its last build's memory and CPU
estimates. In a parallel plan without blocker removals, the scheduler starts
the highest-priority ready build that fits beside the running builds. It
tries smaller packages while a larger one waits. If a single build exceeds
a budget, it can run alone. These estimates cannot prevent an out-of-memory
failure. They never change MAKEOPTS, kill jobs, or enforce process limits.

Only actual source builds with `--smart-jobs` train the estimates, including
serial builds. The first run and binary installs reserve 256 MiB and one
CPU per unknown action. The latest successful sample for each package and
repository lives under the target root in `/var/cache/arise/build-usage-v1/`.
A preview never creates the cache. Missing or unreadable records fall back
to the unknown cost. Rebuilding a package refreshes its sample, including
after version, USE, or toolchain changes.

Arise samples the worker process tree every half second and also checks
the largest individual resident set reported at exit. Adding resident sets
can double-count shared pages. Brief peaks and inaccessible descendants may
be missed. CPU estimates use the highest phase average of user and system
CPU time divided by wall time, with a one-second minimum denominator and
a 0.1 CPU minimum estimate. Averages can hide bursts.

The approval digest includes priorities, budget, and per-action estimates.
Preview again if they change. Resume retains the chosen flags and evaluates
the remaining actions with current measurements.

## Share compiler jobs

Check `arise --help` for `--compiler-jobs`. With that option available,
preview two concurrent package builds with up to eight shared recipe slots.

```sh
arise --pretend --jobs=2 --compiler-jobs=8 --update --deep @world
```

`--jobs` controls packages. `--compiler-jobs` controls cooperating tools
during `src_compile`. Add `--smart-jobs` to use measurements to decide
which packages start together. Its CPU and memory budgets are estimates.

One compile phase can borrow all eight slots. When a second starts,
Arise requests four slots back. Existing recipes finish normally. A busy
tool can reuse tokens before Arise gets them, delaying redistribution.
The remaining phase gets the spare slots back when the other finishes.

Use [GNU Make 4.4](https://www.gnu.org/s/make/manual/make.pdf#page=166) or later through `emake`, or [Ninja 1.13](https://ninja-build.org/manual.html) or later without
an explicit job count. A smaller configured `MAKEOPTS` job count caps a
phase. Explicit ebuild overrides, multiple independent build tools in one
phase, and tools that ignore the FIFO can exceed the pool. Use a work
directory without whitespace. Omit the option or use zero to disable it.
