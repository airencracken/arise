# Command audit after Arise 0.0.64

## What changed

The most urgent regression was a real rollback under `--pretend`. The old
command restored a file in the test root and changed the journal to
`rolled-back`. The CLI regression now checks both preview forms, then performs
a real rollback on that same fixture. Recovery checks all selected journal
roots before writing, including automatic recovery at merge and unmerge.
A preview describes current state. Applying repeats validation.

For an interrupted deployment, preserve the VDB and journals first. Use
`doctor storage`, `doctor vdb`, `recover status` and `maintain merges --check`
to distinguish storage pressure, incomplete records and active journals.
Use `recover inspect-set PATH` to check backup contents and drift. On 0.0.64
avoid using pretend mode for recovery operations. A backup or matching build
evidence is necessary for missing CONTENTS. An empty replacement would lose
ownership information.

The installed Portage 3.0.82.2-r1 scheduler adds 1 GiB per running job
to the configured reserve. Arise previously budgeted 27 GiB for a second
job and 33 GiB for a third. With an 18 GiB reserve those thresholds are
now 19 and 20 GiB. At 7.72 GiB available, ready builds proceed serially.
Arise retains a 1 GiB serial floor by default. Portage allows an idle
scheduler to start the first job without this check. A full filesystem
still stops Arise. Changing `--work-dir` leaves the space requirements of
downloads, installed payloads and recovery data in place.

## Warm CLI measurements

One AMD Ryzen 7 PRO 4750U Gentoo workstation, Linux amd64, December 11.
The comparison used the static 0.0.64 release (a434de3) and a static
development build with the storage and metadata fixes.
Both read the same index. One untimed warmup per tool preceded five timed
runs in rotating order. Times include startup and captured stdout. Output
normalization happens outside the timer. Small differences should be treated as noise.
[Raw milliseconds, row counts and hashes](../evidence/COMMAND_AUDIT_2026-12-11.json)
are available for every measured command.

| Operation | 0.0.64 ms | Audit ms | Python or Perl ms | Native ms |
|---|---:|---:|---:|---:|
| Firefox names, 7 packages | 43.8 | 37.7 | emerge 797.7 | qsearch 44.6, eix 35.7 |
| Exact Firefox name | 14.7 | 12.6 | pquery 334.8 |  |
| Installed Python matches, 5 versions | 7.9 | 7.9 | equery 294.4 |  |
| Best installed Python | 7.6 | 7.4 | portageq 237.2 |  |
| Best visible Firefox | 40.1 | 36.8 | portageq 294.8 |  |
| Nano ebuild path | 6.8, wrong result | 40.5 | equery 323.9 |  |
| Nano 9.2 amd64 keyword | 39.5 | 20.6 | portageq 261.9 | pk 12.7 |
| ARCH | 27.8 | 24.4 | portageq 232.5 |  |
| Six repositories | 7.6 | 7.7 | portageq 232.4 |  |
| Gentoo repository path | 7.3 | 7.6 | portageq 230.2 |  |
| Nano history, 100 of 10,000 synthetic merges | 68.9 | 17.7 | genlop 604.5 | qlop 8.4, emlop 6.9 |
| Owner of /bin/nano | 662.4 | 120.2 |  | qfile 209.4 |
| Installed versions, 1,292 entries | 10.6 | 11.2 |  | qlist 6.0 |
| Installed state, CPVs only | 2,228.2 | 69.1 |  | qlist 6.8 |
| All best visible, 13,763 CPVs | 7,664.5 | 907.8 |  |  |

Each scripted reference agreed on the measured output. Search compares
names, exact search compares the basename, ownership compares the owner CPV,
and listing compares sorted rows including multiplicity. The old raw ebuild
lookup returned Nano 9999. Policy selected 9.2. Use `query --ebuild --local`
for explicit raw lookup. The all-visible comparison checks 13,763 CPVs
against 0.0.64 and has no independent whole-tree reference. The two
installed listings returned the same 1,292 CPVs. Use `installed --versions`
for the fast directory listing. `state installed-cpv` also reads committed
record metadata.

The Rust comparison uses pk 0.0.31 with an explicit Gentoo repository
path. The keyword comparison projects both metadata outputs and the
showkw table onto the amd64 keyword of Nano 9.2. They agree on stable.
Arise can now return exact version metadata even when make.conf is unreadable.
An unversioned request still evaluates visibility. Separately,
`pk --portage repo list` reported three repositories and configuration
errors, while Arise and Portage listed six. That mismatch is excluded
from the speed comparison.

History uses a generated plain log of 10,000 merges, including 100 Nano
merges lasting 18 seconds each. The harness checks Nano identity and count
across tools and completion, CPV and duration on the Arise JSON side.
Output formats and fields differ. Host log access is unnecessary. Tests
cover rotations, repeated lines, malformed input and interrupted operations.
Performance on cold storage and unrelated workloads remains unmeasured.

Reproduce with two binaries and an existing readable index. The script
uses the reference commands in the table. Check the `agrees` fields before
comparing timings.

```sh
python3 scripts/compare-queries.py --base /path/to/arise-0.0.64 \
    --arise /path/to/arise --db /path/to/index --rounds 5 --pkgcraft
```

## Command coverage

All 35 advertised routes returned help successfully. The table distinguishes
measured comparisons from test coverage. No live package install, removal,
rollback, sync or kernel change was used to establish correctness.

| Routes | Evidence and remaining limits |
|---|---|
| search, query, info, installed, state, history | Comparisons above. Version ranges, slots, repository qualifiers, numeric binary build IDs, rooted payload inspection and index-independent installed state have regression coverage. |
| doctor, recover | Temporary VDB damage and recovery tests, storage boundaries and real rollback on an isolated root. Old phase ABI markers are reported separately from integrity findings. |
| maintain, select, deselect | Maintenance checks and world mutation tests. Completion now includes moveinst, merges and resume. |
| install, uninstall, unmerge, remove, depclean, prune | Resolver and executor tests, shared root validation and storage admission. No new world plan equivalence claim. |
| sync, index, dispatch-conf, config, quickpkg | Preview dispatch, isolated command and package capture tests. Ebuild phases and remote synchronization were not timed. |
| env-update, ldconfig, news | Disposable ROOT with actual environment files, a recording linker stub and local news markers. |
| audit, perl-cleaner, python-cleaner, preserved-rebuild, revdep-rebuild | Existing transition and rebuild tests plus preview guards. No live transition drill. |
| inspect, profile, plan-diff, bug-report, bench | Existing tests and CLI help. No external speed claim. |

Pkgcruft 0.0.18 scanned Gentoo's Nano directory and reported an unsorted
local USE flag. It rejected the locally synced arise-overlay directory
because profiles/eapi was absent and the resulting EAPI 0 was unsupported.
This observation applies to that checkout. It contained versions 0.0.57,
0.0.58 and 9999. Repository QA is a different task from installed VDB checks.
