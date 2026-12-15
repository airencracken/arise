# Rescue and query audit, 2026-12-11

These are development measurements against `18fd904` on a Gentoo amd64
workstation with 1,292 installed records. The [raw data](../evidence/RESCUE_SUITE_2026-12-11.json)
includes all samples, reference tool output fingerprints and resolver allocation counts.
The baseline and development binaries used `CGO_ENABLED=0 go build -trimpath`.
Runs started fresh processes with warm filesystem caches. No host cache was dropped.

## Measured performance

| Median elapsed time | Baseline | Development | Target |
|---|---:|---:|---:|
| Python inventory | 930.5 ms | 377.2 ms | 400 ms |
| Installed versions | 10.8 ms | 11.0 ms | 7 ms |
| Committed identities | 26.3 ms | 19.0 ms | 12 ms |
| Filtered history | 11.4 ms | 12.1 ms | 8 ms |
| Best installed Python | 7.6 ms | 7.6 ms | |
| 2,000 records, empty index | 230.1 ms | 229.5 ms | |
| Same index, unchanged | 180.2 ms | 191.6 ms | |
| Same index, one record changed | 187.6 ms | 190.8 ms | |

Python inspection now uses up to eight workers and skips unrelated manifest
rows. Nine alternating pairs of `arise --json python-cleaner --check`
produced byte-identical JSON with status 1 for findings. The timer included
the GNU time wrapper for peak RSS. Committed identities use directory-relative
metadata reads and recheck files and directory identity. Native listings
remain faster. Small listing and history differences do not establish a win.

The history fixture has 10,000 merges and 100 matching transactions.
All normalized query results agreed. The five index rounds per build used a
new private repository and database each time. Counts were checked after
each publication. Incremental updates still incur snapshot publication costs.
The resolver microbenchmarks showed about 880 kB allocated per pinned world
and 260 kB per bridge case. Peak RSS is a separate process measurement.

```sh
python3 scripts/compare-queries.py --base "$BASE" --arise "$ARISE" --db "$DB" --only versions,state,history,best --rounds 9
python3 scripts/bench-index.py --arise "$ARISE" --count 2000 --rounds 5
go test ./internal/resolve -run '^$' -bench 'Benchmark(BridgeRepair|PinnedWorld)$' -benchmem -benchtime=10x -count=5
```

## Regression cases

- A [reduced public Gentoo index](../../../cmd/arise/testdata/rescue/Packages)
  preserves the entry for which 2.23 build 6 and the relevant header fields.
  Portage's compact records omit default SLOT or EAPI and use REPO for the
  repository. The parser now produces candidate metadata for 18,770 of
  18,770 records instead of 4,986. This count says nothing about whether
  those binaries would run on a specific host.
- For one independently downloaded archive, size, BLAKE2b, SHA512 and
  selection metadata matched. The same dependency preview rejected glibc
  2.42-r4 and accepted 2.42-r5. Production signing trust was not tested.
  To replay on a local mirror with Packages and one or more archives, run
  `ARISE_TEST_BINHOST="$DIRECTORY" go test ./internal/binpkg -run TestExternalBinhost -count=1 -v`.
- Disposable signing keys and roots cover required signature policy,
  mismatched hook declarations, pre-install failure, post-install failure
  after commit and a successful signed GPKG. The executor test kills two
  successive processes during parallel work with simulated runners. It
  checks each remaining queue, selections, options and final bookkeeping.
  The work directory test separately kills a real lock holder.
- Source fixtures cover USE, masking, keywords, combined exceptions, a new
  slot, unavailable packages, retained damage, a build cycle and an upgrade
  through an intermediate version. The cycle passes a final-state-only
  check but cannot bootstrap. The strict planner rejects it.
- The read-only linkage pass reported nine permission failures and two
  absent recorded objects. These need inspection before rebuilding anything.
  Mounted-root fixtures cover missing providers, truncated headers,
  incompatible ELF classes and toolchain entry points.

## Frozen world replay

Four read-only, network-isolated mounts supplied the VDB, repositories,
profile and world for `arise --json rescue plan @world`. The choice and
slot fixtures each yielded two ordered actions. The twelve-branch fixture
yielded 25. The control retained unsatisfied dependencies including
virtual/perl-CPAN-Meta-Requirements, so strict validation returned status
1 and no actions. On the workstation an invalid thinkfan RDEPEND prevented
planning. A separate partially repaired copy still had an invalid Clang
REQUIRED_USE. Neither inventory was modified.

See the [frozen world comparison](../../audits/FROZEN_WORLD_2026-12-11.md) for a separate
installed-system case. The current tests do not establish full loader
equivalence, recovery across arbitrary historical profiles or end-to-end
reboot recovery on a damaged live host.
