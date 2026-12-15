# Arise

Arise is an experimental package manager for Gentoo Linux. It combines search,
dependency resolution, repository sync, installed-package inspection, source
builds and recovery in a statically linked Go binary. It reads your existing
`/etc/portage` configuration and uses familiar package atoms.

**Make easy things trivial. Make hard things possible.** Arise aims for
speed, accuracy, safety and utility. If Python breaks, you can start with
the [recovery guide](docs/rescue.md) even on a system managed entirely by Portage.
If emerge runs but cannot resolve a world update, follow the
[stuck update walkthrough](docs/stuck-updates.md).

Releases are testing-keyworded for `~amd64`. Keep Portage installed for reference
and recovery. See the [compatibility matrix](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
for supported and incomplete workflows.

[Project site](https://airencracken.github.io/arise/) ·
[Command reference](https://airencracken.github.io/arise/commands.html) ·
[Recovery guide](docs/rescue.md) · [Benchmarks](https://airencracken.github.io/arise/benchmarks.html)

## Install

Add the [overlay](https://github.com/airencracken/arise-overlay):

```sh
eselect repository add arise-overlay git \
  https://github.com/airencracken/arise-overlay.git
emaint sync -r arise-overlay
```

Accept the testing keyword in `/etc/portage/package.accept_keywords/arise`:

```text
sys-apps/arise ~amd64
sys-apps/arise-bin ~amd64
```

Install the prebuilt static binary, or use `sys-apps/arise` for a source build:

```sh
emerge --ask sys-apps/arise-bin
```

The two packages are mutually exclusive. Source releases build offline from a
verified vendor archive; the optional `pie` USE flag selects a PIE build.

To update a source installation from an older Arise with broken phase state,
bootstrap the replacement using Portage:

```sh
emaint sync -r arise-overlay
emerge -1 =sys-apps/arise-0.0.67
arise index
```

The final command refreshes Arise's metadata index after Portage synchronizes
the overlay; installing Arise does not refresh that index automatically.

## Use

```sh
arise sync
arise search firefox
arise query --versions www-client/firefox
arise installed --owner /usr/bin/gcc
arise inspect sys-devel/gcc
arise profile show --explain
arise profile list
arise history --since 7d
arise history stats firefox
arise --pretend install app-editors/vim
arise --pretend --verbose --update --deep --newuse @world
arise dispatch-conf
arise news display
arise recover status
```

Since 0.0.66, `arise dispatch-conf` can keep your local values
and bring in new options. Press `p` to pick settings, `a` to add all
new settings or `v` to use Vimdiff. Review the staged diff before pressing
`u`. See [configuration merges and recovery](docs/rescue.md#merge-and-restore-protected-configuration)
for editor preferences and recovering a previous version.

`sync` and `index` evaluate uncached overlay metadata with an isolated Bash
worker. Run `arise index` after upgrading to refresh existing entries. Git sync
honors repository `clone-depth` and `sync-depth`; `0` requests full history.

For new checkpoints, `arise --resume` restores build, binary package,
signature and job settings. Resume with the original root, VDB, world file
and Portage configuration. Arise resolves the remaining packages again.

Create a local diagnostic bundle with `arise bug-report --output arise-bug-report`.
The [bug-report guide](docs/bug-report.md) explains collection and redaction.
Use `arise --help`, `man arise` or the [documentation index](docs/README.md) for
command details.

`arise history` reads merge, removal, and sync history from Portage-compatible
logs, including rotated gzip/bzip2 files. Use `--show-estimates` on an install
or pretend plan for historical timings and a dependency-aware parallel ETA.
See [history and timing](docs/history.md) for filtering, JSON, and estimate limits.

`arise profile show` displays inherited profile defaults and policy;
`--explain` includes their ordered source contributions and `--json` emits a
versioned report. `arise profile list` finds advertised profiles for the active
architecture; `arise profile diff REPOSITORY:PROFILE` shows what changes with
another profile. See [profile inspection](docs/profile-inspection.md) for scope
and examples.

## Machine-readable output

Put `--json` before the command to use Arise from a script. For example,
these queries return the installed versions of Python, the dependencies
recorded for a package, and pending configuration updates.

```sh
arise --json installed --match dev-lang/python
arise --json query --metadata=RDEPEND --type=installed app-laptop/thinkfan
arise --json --pretend dispatch-conf
```

Check the exit status as well as stdout. A missing package or a diagnostic
finding can produce valid JSON and exit 1. See the [JSON guide](docs/json.md)
for fields, examples, and commands that require `--pretend`.

## Correctness and performance

Arise validates a proposed package plan against an independently constructed
final state before execution. Transactions use verified sources, isolated build
phases, collision checks, durable journals and serialized filesystem/VDB
commits. Recovery guarantees and unsupported boundaries are described in the
[compatibility matrix](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md).

### Finish more builds sooner (development)

```sh
arise --pretend --jobs=2 --smart-jobs --show-estimates --update --deep @world
```

With two workers, starting a long dependency chain early can keep the second
worker busy while the first builds prerequisites. Arise compares three orders
using local history and gives shorter builds priority when that improves mean
completion time without increasing the predicted total. Only ready packages
compete for a slot. [How scheduling works](docs/history.md#parallel-build-order-development)

In three paired runs with six small ebuilds, median install time fell from
**16.33 s to 12.17 s** (25.5%) against Arise's default order. Each ebuild
compiled C after a controlled delay. This isolates queue order. It says
little about a CPU-saturated desktop rebuild or how Portage would perform.
[Method and raw results](docs/audits/SMART_JOBS_2026-12-14.md)

Smart jobs also learns memory and CPU use from successful source builds.
If two large builds would exceed the estimated budget, Arise can start
a smaller ready package alongside the first. In an isolated three-package
test, a 160 MiB budget kept two 96 MiB allocations apart while letting the
small one overlap. It took 10.36 s versus 12.37 s serial and 6.75 s with
a roomy 512 MiB budget. The budget guides admission without enforcing a hard limit.
[Budget options and measurement limits](docs/history.md#memory-and-cpu-budgets)

### Explain and rehearse a change (development)

```sh
arise why llvm-core/llvm:19
arise simulate --remove llvm-core/llvm:19
arise simulate @world
arise solve @world
```

On a Gentoo system with 1,292 installed packages, the 94-action world
preview exposed **one new runtime failure** beyond 39 existing findings.
The proposed OpenMP upgrade broke the subslot recorded by llama-cpp.
The solver found a dependency-valid alternative with 17 targeted removals,
four Perl repairs and 70 world actions. It kept existing slots for installed
packages and held Go and Firefox at their installed versions. This was a
read-only experiment. Version holds can delay important updates.
See [what the commands check](docs/rescue.md#rehearse-a-change) and
[the evidence](docs/audits/TARGETED_RESCUE_2026-12-12.md#world-update-experiment).

### Rescue search effort (development)

`arise rescue plan` starts at normal effort and continues at deep if
needed. Set [an explicit effort](docs/rescue.md#choose-how-far-to-search)
to limit the search or investigate harder cases. On six solvable
[repair fixtures](docs/audits/RESCUE_EFFORT_2026-12-14.md), quick found
two solutions, normal three, deep five and exhaustive all six. All four
levels rejected a seventh case that required a profile-masked flag.
These are small regression tests. On a separate 1,292-record host,
all four levels proposed the same cleanup and four package actions.

On a [January 2024 Gentoo stage3](docs/audits/HISTORICAL_RESCUE_2026-12-14.md)
with Python 3.11 missing, all four levels found the same **nine-action
repair plan in under a second**. A separate install preview matched every
action. Four actions need new slots, so the plan requires manual review.
Removing the matching `emerge` script too blocked the source repair.

### Getting Python and emerge running again (development)

With [`arise rescue launchers`](docs/rescue.md#restore-missing-python-and-portage-launchers),
all **seven damaged stage3 copies** could import Portage and run
`emerge --version` again. Two needed only the installed link records.
Five needed a trusted matching backup for missing executables. No
packages were removed or upgraded. See the
[isolated runtime checks](docs/audits/HISTORICAL_RESCUE_2026-12-14.md#launcher-recovery-and-runtime-checks).

Without a backup, [`arise rescue bootstrap`](docs/rescue.md#start-portage-without-a-backup)
started Python and emerge in **six of six isolated tests**. Four had
lost the versioned Python executable. Two had lost both python-exec
dispatchers. The temporary launchers left package files alone.
Both old systems still had blockers in `arise --deep simulate @world`.
See the [startup and upgrade results](docs/audits/BOOTSTRAP_2026-12-14.md).

### Smaller USE proposals and a reboot test (development)

For Ceph 20.1.1-r1, Arise found a verified Python 3.13 preview with
**87 package.use entries and 124 actions**, down from 90 and 129.
A separate option disables the Ceph manager and needs 61 entries and
96 actions. Both would downgrade libfmt from 12.1.0 to 11.1.4 on the test
host. Arise shows that cost before you decide. The extra search takes
longer on this blocked request. See the [replay results](docs/audits/USE_AND_REBOOT_2026-12-14.md).

In a four-package guest, an interrupted world update resumed after reboot
and reused **all three remaining archives**. After rollback and another
boot, both recovery sets verified and PostgreSQL and Redis returned the
original data. The service binaries stayed at the same versions.

### Recovery after a merge and faster plan previews (development)

After a logrotate merge changed shared directories in a disposable root,
Arise reused **73 of 73 recovery archives**, up from two. Median
publication time fell from **43.21 to 7.64 seconds** across three pairs.
The resumed set linked 2.20 GB of archives. Restoring into an empty root
reproduced all 33,404 checked payload paths and the 13 updated directory
timestamps. Keep a [schema 2 reader](docs/rescue.md#verify-a-recovery-set)
with backups that use this feature.

On 1,292 installed records, reading small files concurrently cut median
fingerprint time by 38–43%. End-to-end JSON preview time fell by 18–21%
for xz-utils, Arise and a seven-action complete graph. All 24 pairs had
identical state and plan digests. See the [measurements and test limits](docs/audits/RESUME_REUSE_2026-12-14.md).

### Guided repair and rollback (development)

On December 14, `arise rescue` ran on a network-isolated copy of 1,292
installed records. It backed up 21 packages, removed 17 retired packages
and repaired four Perl packages. **Installed dependency findings fell
from 39 to five to zero.** Both older kernel source trees stayed installed.
Two missing self-test objects and nine unreadable files remained visible
for review. Rollback reproduced the original rescue report byte for byte.

The revised resolver avoided unrelated Go rebuilds during the Perl repair.
In a separate seven-action comparison, median complete-graph time fell
from 28.73 to 26.73 ms. End-to-end time stayed near 813 ms. See the
[repair, world previews, rollback and timings](docs/audits/GUIDED_RESCUE_2026-12-14.md)
and [how to run guided repair](docs/rescue.md#guided-repair).

### Earlier targeted cleanup comparison (December 12)

On one Gentoo amd64 system with 1,292 installed records, Arise and emerge
selected the same 19 exact versions for removal in every preview. Median
elapsed time was **604 ms for Arise and 7.05 s for emerge** over five
warm runs. The comparison covers this target list and says nothing about
unrestricted depclean or removal speed.

With no targets, `arise rescue plan` found those 19 candidates and four
Perl repairs in **1.19 s**. The projected runtime dependency findings fell
from 39 to five after cleanup and to zero after the rebuilds. The system
was left unchanged. See the [comparison and raw timings](docs/audits/TARGETED_RESCUE_2026-12-12.md)
and the [read-only workflow](docs/rescue.md#preview-targeted-cleanup).

On a network-isolated copy, the development `rescue apply` command
performed the 19 removals and four source repairs. **Installed dependency
findings fell from 39 to five to zero.** The four LLVM and missing-file
findings cleared when their obsolete owners were removed. Nine unreadable
files remained. Restoring the 23-package recovery set reproduced the original
`doctor rescue` report byte for byte. See the
[execution and rollback checks](docs/audits/TARGETED_RESCUE_2026-12-12.md#execution-and-rollback)
and [approval workflow](docs/rescue.md#apply-a-reviewed-repair).

### Recovery speed and interruption testing in 0.0.67

Automatic recovery sets now use built-in zstd. A missing `bzip2` program
can no longer block that backup. Over three captures per codec, median
time fell from **204 to 47 ms** for strace and **3,322 to 689 ms** for
vim-core. The latter archive grew by about 8%. See the
[capture measurements](docs/audits/TARGETED_RESCUE_2026-12-12.md#recovery-capture-measurements).

**One 0.0.67 candidate completed all 95 world actions without version
holds** in an [offline Gentoo guest](docs/audits/STABILIZATION_0.0.67.md).
After 17 removals and four Perl repairs, dependency findings fell from 39
to zero. We interrupted the update after its first commit and rebooted.
All 94 pending actions matched the preview. After the update and another
OpenRC boot, dependency, VDB and LLVM checks passed. Eight existing ELF
findings and eight protected configuration updates remained.

Rollback restored 80 predecessors. PostgreSQL and Redis read the original
test data both after the update and after restore. All 15 new installations
matched signed receipts. Arise withheld uninstall targets because the new
kernel sources matched a world selection. A separate review confirmed
the exact 15 removals in the guest. See the
[earlier rehearsal](docs/audits/WORLD_REHEARSAL_2026-12-13.md) for the
original action list and interruption tests.

Use `arise recover plan-rollback PATH` to see which new installations
committed, how restoring the old slots affects dependencies and which
removals need separate review.

**Recovery capture on resume was 6.7 times faster** in a
[75-package replay](docs/audits/WORLD_REHEARSAL_2026-12-13.md#replaying-recovery-capture).
Median publication time fell from 52.546 to 7.864 seconds. All 75 unchanged
archives shared 2.28 GB with the original set. In the guest, only two of
79 archives could be shared after an actual merge and reboot. Plan for
a fresh capture when files or metadata change.

[Rollback testing](docs/audits/TARGETED_RESCUE_2026-12-12.md#interruption-and-rollback)
caught a restore bug that could overwrite a local configuration edit
on the next restore. With the fix, replaying the 91 restores matched
all 50,413 original payload paths checked. One of 39,639 VDB files
differed because GIMP had three stale configuration update records.
Separately, rolling back the final 60 packages in the guest matched
910 selected VDB files and both world files.

### 0.0.66 query comparison

On Gentoo amd64 with 1,292 installed records, the candidate and all
reference tools agreed on the normalized results below. These are medians
in milliseconds from eleven warm runs per command with fresh processes.

| Query | 0.0.65 | 0.0.66 candidate | Other tools |
| --- | ---: | ---: | --- |
| Installed versions | 12.0 | 9.3 | qlist 5.5 |
| Committed installed identities | 68.1 | 19.6 | qlist 6.0 |
| Filtered merge history | 17.1 | 11.7 | emlop 7.1, qlop 7.7, genlop 606.5 |
| Best installed Python | 8.0 | 7.6 | portageq 239.6 |
| Firefox search | 44.7 | 39.1 | eix 38.0, qsearch 44.7, emerge 797.1 |
| Nano amd64 keywords | 26.0 | 19.3 | pk 13.3, portageq 264.1 |

The committed identity check verifies VDB files and directory stability.
The qlist comparison measures the same resulting names on this host.
The 7, 12 and 8 ms targets for versions, state and history remain open.
See the [release audit](docs/audits/STABILIZATION_0.0.66.md) and
[raw measurements](docs/evidence/STABILIZATION_0.0.66.json).

### Recovery and query measurements after 0.0.65

On a 1,292-package workstation, the Python inventory took **377 ms**
instead of 930 ms with identical JSON across nine paired runs. Committed
package identities took **19.0 ms** instead of 26.3 ms. Simple listings
and history still trail native tools. These are local measurements against
`18fd904`, including process startup.

| Query | Development | Reference |
|---|---:|---:|
| Installed versions | 11.0 ms | qlist 6.1 ms |
| Filtered history, 100 of 10,000 merges | 12.1 ms | genlop 605.6 ms, qlop 7.6 ms, emlop 8.0 ms |
| Best installed Python | 7.6 ms | portageq 234.7 ms |

Arise read selection metadata for all 18,770 entries in one public Gentoo
binhost index, up from 4,986. One independently built GPKG matched both
advertised digests and the planned metadata. See the
[methods and limits](docs/audits/RESCUE_SUITE_2026-12-11.md) and
[raw measurements](docs/evidence/RESCUE_SUITE_2026-12-11.json).

### Command audit after 0.0.64

On one Gentoo workstation, Arise was **8.0× to 37.3× faster** than the
Python and Perl references on [11 matched queries](docs/audits/COMMAND_AUDIT_2026-12-11.md).
The medians below include process startup. Results vary with cache state and
machine load. Native tools still lead on simple listings and filtered history.

| Query | Arise 0.0.64 | Audit build | Python or Perl | Native |
|---|---:|---:|---:|---:|
| Firefox names, 7 packages | 43.8 ms | 37.7 ms | emerge 797.7 ms | qsearch 44.6 ms, eix 35.7 ms |
| Installed Python matches, 5 versions | 7.9 ms | 7.9 ms | equery 294.4 ms |  |
| Nano 9.2 amd64 keyword | 39.5 ms | 20.6 ms | portageq 261.9 ms | pk 12.7 ms |
| Nano history, 100 of 10,000 synthetic merges | 68.9 ms | 17.7 ms | genlop 604.5 ms | qlop 8.4 ms, emlop 6.9 ms |
| Owner of /bin/nano | 662.4 ms | 120.2 ms |  | qfile 209.4 ms |
| Installed versions, 1,292 entries | 10.6 ms | 11.2 ms |  | qlist 6.0 ms |
| Installed state, CPVs only | 2,228.2 ms | 69.1 ms |  | qlist 6.8 ms |
| All best visible, 13,763 CPVs | 7,664.5 ms | 907.8 ms |  |  |

See the [raw samples and normalized output hashes](docs/evidence/COMMAND_AUDIT_2026-12-11.json).
The audit also caught an incorrect result in the old ebuild lookup. It chose
Nano 9999 while the current policy and `equery which` selected 9.2.

### Frozen world updates against Portage

In a test with 20 competing backend choices, Arise used exact world pins to
select all 41 actions with **zero retries**. Portage 3.0.82.2 exhausted a
budget of 20. With a larger budget it used 40 retries and matched Arise.

| Equivalent pretend plans | Arise | emerge | Speedup |
|---|---:|---:|---:|
| Workstation control, 132 actions | 1.382 s | 19.853 s | 14.37× |
| Twenty backend choices, 41 actions | 46 ms | 1,647 ms | 35.80× |

The workstation control excluded eight damaged installed records and hid
24 old Arise build markers in a disposable copy. The markers explained
all 24 additional reinstalls. On the original snapshot, Portage stopped
on malformed LLVM metadata. Arise planned 155 actions and reported 88
pre-existing validation issues. No live packages changed.

See the [frozen inputs, live tests and offline replay](docs/audits/FROZEN_WORLD_2026-12-11.md)
and [timings and hashes](docs/evidence/FROZEN_WORLD_2026-12-11.json).
The table shows medians from three and five paired warm runs respectively.

### Resolving conflicts and finding binary builds

With one retry, Arise now solves four regression cases that previously
stopped. Three change a backend choice while keeping twelve unrelated
packages at their latest versions. The fourth preserves an installed
consumer by choosing a different backend. Use `--pretend --verbose` to
see which choices the resolver reconsidered.

| Controlled Arise benchmark | Earlier build | Changed build | Speedup |
|---|---:|---:|---:|
| Resolve a conflict with six unrelated choices | 23.85 ms | 0.95 ms | 25.2× |
| Plan 12 targets from 24 local GPKGs | 32.79 ms | 2.07 ms | 15.8× |
| Look up one binary in 10,001 in-memory entries | 6.11 ms | 0.17 ms | 35.6× |

These medians cover five samples per build. The conflict benchmark dropped
from 64 retries to one. On a Gentoo workstation the new binary lookup
matched a full inventory of all 1,053 readable archives. See the
[fixtures and limits](docs/audits/PLANNING_2026-12-11.md) and
[raw samples](docs/evidence/PLANNING_2026-12-11.json).

### Recovering a Portage system and resolving conflicts

On a disposable Gentoo root originally managed by Portage, a development
build restored Python, resumed a killed native extension rebuild and got
`emerge --pretend` working again. The test used a known-good interpreter
payload and a compiled extension. It preserved the other Python slot, world
file, local configuration and an unrelated file.

In a separate test with ten conflicting provider choices, Arise verified
the same 21 package versions as Portage. The development build needed zero
retries, the previous Arise build used ten and Portage used 30 with a limit
of 100. At a limit of 20, Portage reported a slot conflict.

| Warm query, nine rounds | Arise at 5a018c6 | Development build | Other tools |
|---|---:|---:|---|
| Installed state, 1,292 CPVs | 67.37 ms | 25.30 ms | qlist 5.75 ms |
| Nano history, 100 of 10,000 merges | 17.22 ms | 12.45 ms | genlop 606.65 ms, qlop 7.67 ms, emlop 7.28 ms |
| Best installed Python | 8.10 ms | 7.98 ms | portageq 235.66 ms |

Medians include startup. The normalized results agreed. Arise checks more
metadata than a simple directory listing and reports status and duration
for history. See the [test setup and limits](docs/audits/PORTAGE_RESCUE_2026-12-11.md)
and [samples and hashes](docs/evidence/PORTAGE_RESCUE_2026-12-11.json).

### Diagnosing an interrupted upgrade

On **0.0.66 or later**, start with `arise doctor rescue`.
Use `arise doctor portage` to inspect saved emerge work. Both checks run
without Python, a profile or an Arise index. They leave the system unchanged.

Use `arise doctor linkage` to check recorded ELF files and
`arise rescue plan sys-apps/portage` to search for an ordered repair.
Without a repository, use `arise rescue plan --binary sys-apps/portage`
with a local binary cache. See the [recovery guide](docs/rescue.md#plan-a-repair-without-changing-the-target)
for policy suggestions, trust requirements and cleanup after interruption.

Start with these read-only commands. They work without
a repository index. Set `ROOT` to the mounted system for an offline check.
Use explicit directory flags for journals or package storage kept elsewhere.

```sh
arise doctor storage
arise --json doctor vdb
arise doctor deps
arise doctor llvm
arise recover status
arise state installed-cpv
```

Preserve the installed database and journals before repairs. Inspect a
recovery set with `arise recover inspect-set PATH`. **On 0.0.64, do not use
`--pretend` to preview recovery writes.** That version can apply the operation.

On a disposable copy, `arise maintain vdb` reconstructed 17 malformed
dependency fields across eight packages from a trusted repository snapshot.
All 1,292 installed records remained. Portage could then resolve the world
update. Arise included all 131 Portage actions plus 24 reinstalls for older
build markers. See the [repair procedure](docs/rescue.md#repair-installed-dependencies)
and [comparison](docs/audits/FROZEN_WORLD_2026-12-11.md#repair-with-all-installed-records).

### Tracking down installed dependency failures

`arise doctor deps` reports unmet runtime requirements, installed
candidates and invalid USE constraints without loading the repository.
Add `--suggest` for same-slot rebuild previews or `--without` followed by
exact installed versions to simulate a removal.

On the 1,292-record copy, the median scan took **109 ms**, or **138 ms**
with source lookup. The [follow-up audit](docs/audits/INSTALLED_DEPS_2026-12-11.md)
traced 61 of 101 findings to incorrect subslot matching and 21 to
incomplete Clang and LLVM metadata. See the
[samples and checksums](docs/evidence/INSTALLED_DEPS_2026-12-11.json).

On a disposable Gentoo copy, eight virtual removals and four source jobs
cleared the remaining **19 findings**. Restoring both recovery sets brought
all 19 back. Repeating the repair cleared them again. All 326 dynamic ELF
files checked resolved their libraries, but Clang 19 had no registered
targets and could not compile C. The [execution audit](docs/audits/REPAIR_EXECUTION_2026-12-11.md)
covers the failed build, rollback, runtime checks and world comparison.

In 0.0.65, `arise doctor llvm` checks generated LLVM target lists and
Clang driver imports without executing either tool. It identified both
broken slot 19 packages on that system. Arise now passes the selected
targets to both builds and checks staged images before installation.
See [how to check and rebuild an affected slot](docs/rescue.md#check-llvm-and-clang-targets).

With no preservation registry, `arise --pretend --json preserved-rebuild`
previously selected 577 packages from library filenames. It now selects
none on that copy. Median time fell from **6.00 s to 69 ms** across
[three warm runs](docs/evidence/REPAIR_EXECUTION_2026-12-11.json).

### Python rescue and binary packages

Run `arise python-cleaner --check` to inspect a system even when Python
cannot start. On a trusted root, add `--probe` to test startup and the
interpreter version. Use `--pretend` to resolve the proposed repairs.
The [rescue guide](docs/rescue.md) covers mounted roots, checkpoints,
unavailable packages and signed binary installs.

| Operation | Earlier build | Audit build | Speedup |
|---|---:|---:|---:|
| Python inventory, warm CLI median | 1.946 s | 784 ms | 2.48× |
| Extract a decoded 4 MiB GPKG image | 37.58 ms | 10.38 ms | 3.62× |

The Python report and plan matched across five timed runs per build.
The image benchmark excludes decompression and merge. Arise still writes
zstd GPKGs. Tests installed Portage-generated GPKGs using zstd, gzip,
bzip2, xz, lz4, lzip, lzop and uncompressed tar into disposable roots.
See the [test scope](docs/audits/RESCUE_2026-12-11.md) and
[raw samples](docs/evidence/RESCUE_2026-12-11.json).

### Tree benchmark follow-up

The [follow-up tests](docs/audits/TREE_FOLLOWUP_2026-12-12.md) found
verified alternatives for all three blocked installs. PySide needed
`--update --complete-graph`. LibreOffice and Ceph also needed coordinated
USE changes. The original requests still fail until the operator reviews
the alternatives. All three previews passed when replayed in private
configurations.

After four Perl repairs in a disposable root, **Arise and Portage agreed
on all 119 Dist-Zilla actions**. Median planning times were 925 ms and
3,190 ms respectively over three timed pairs. The default search now
finds installed packages absent from the index. All five nonempty key
lists matched emerge. Use `arise search --repo-only python` for the
repository view used by eix. All six eix comparisons matched.
See the [samples](docs/evidence/TREE_FOLLOWUP_2026-12-12.json) for the
test inputs, timing scope and unresolved search miss status difference.

### Original tree benchmarks (development)

`arise-perf -discover /var/db/repos/gentoo` generated six searches and
12 pretend plans. It picked packages with unusually many dependencies,
alternatives, USE constraints, blockers or slot bindings. **Eight plans
matched Portage** and three searches returned the same package keys.
Both tools rejected three plans. Dist-Zilla exposed a stale Perl binding,
two searches exposed installed packages missing from the repository
index and an empty search returned different exit codes.

On the eight matching plans the median Arise times were 2.85× to 7.70×
faster than Portage on this machine. A separate Arise comparison cut
the median time to print 2,295 `lib` package keys from 376 ms to 27 ms.
All six searches matched a freshly built eix index, with Arise taking
13.9–17.5 ms and eix taking 43.3–113.5 ms per query (medians). These exploratory
measurements ran alongside a VM building or restoring packages.
See the [results and differences](docs/audits/TREE_BENCHMARKS_2026-12-12.md),
[raw samples](docs/evidence/TREE_2026-12-12.json) and
[workload generator](misc/PERFORMANCE.md#find-difficult-packages-in-a-gentoo-tree).

### Warm-cache benchmarks

On December 11, 2026, Arise `1aced10` previewed a Nano reinstall in
**389 ms**, **5.62× faster than Portage**. Both tools selected the same
version, slot, repository and USE flags. The plan comparator verified
equivalent final states.

| Workload | Arise `7d54641` | Arise `1aced10` | Portage 3.0.82.2 |
|---|---:|---:|---:|
| Firefox search, 7 packages | 37 ms | 36 ms | 797 ms |
| Python dependency search in app-arch, 8 names | 2.123 s | 32 ms | — |
| Firefox name and description search, 14 names | 1.807 s | 767 ms | — |
| Nano reinstall, 1 action | 398 ms | 389 ms | 2.185 s |
| Deep world update, 155 actions | 1.519 s | 998 ms | — |

The two Arise builds produced identical search output and matching plan and
state hashes. The world preview took **34% less time**. Portage selected 131
actions and Arise added 24 reinstalls, so the world comparison above covers
Arise only. Each cell shows the median of five warm runs on one Gentoo
workstation. See the [method and limitations](docs/performance-results.md)
and [raw samples](docs/evidence/PERFORMANCE_FOLLOWUP_2026-12-11.json).

#### Earlier December 11 measurements

| Workload | Arise `cdba3bb` | Arise `dea9afe` | Portage 3.0.82.2 |
|---|---:|---:|---:|
| Firefox search, 7 packages | 321 ms | 38 ms | 795 ms |
| Nano update, no changes | 1.108 s | 363 ms | 2.143 s |
| Nano reinstall, 1 action | 1.166 s | 419 ms | 2.245 s |
| Deep world update | 4.120 s | 1.515 s | 21.107 s |

The world plans differed. Arise `dea9afe` selected all 131 Portage actions
plus 24 rebuilds of packages built by older Arise workers. Both plans passed
validation. The table shows median wall times for searches and previews on
one Gentoo workstation. It excludes compilation and installation.

See [performance results](docs/performance-results.md) for the method,
[raw samples](docs/evidence/PERFORMANCE_AUDIT_2026-12-11.json) and earlier
measurements, including the 0.0.42 world-update blocker fix.

## Build and contribute

Requires Linux and Go 1.26.3 or newer:

```sh
git clone https://github.com/airencracken/arise.git
cd arise
make build
make static
make test
make vet
```

See the [development guide](docs/development.md), [open work](PUNCHLIST.md) and
[0.0.67 release notes](docs/releases/0.0.67.md). Arise is maintained by one
developer with AI assistance. Portage, Gentoo, eix, Gentoolkit, portage-utils and
pkgcore/pkgcheck provide the reference behavior and comparison tools.

GPL-3.0. See [LICENSE](LICENSE).
