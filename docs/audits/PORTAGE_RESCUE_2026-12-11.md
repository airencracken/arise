# Portage-only rescue and planner checks, December 11, 2026

Development work after 0.0.65. See the [operator guide](../rescue.md)
and [measurements and hashes](../evidence/PORTAGE_RESCUE_2026-12-11.json).
These tests used a disposable root. No workstation packages were changed.

## Starting without Arise

Portage 3.0.82.2 installed four fixture packages in an isolated Bubblewrap
namespace with a small profile and repository. The initial installed database
came from emerge. There was no Arise index or saved Arise transaction.
The root exposed read-only host tools and libraries alongside private writable
copies of the executables and Python 3.14 library tree. It shared the host
kernel. The experiment did not build a new system or compile CPython.

1. Install two Python slots, a native consumer and a consumer whose ebuild
   is then removed. Save hashes of local configuration, a separate file,
   world and the parallel interpreter.
2. Remove the 3.14 executable, ssl.py and json/__init__.py. Truncate the
   native extension. With broken JSON, emerge reported that it could not
   load mtimedb. Without the interpreter the wrapper exited 127.
3. Run `arise index`, inspect `python-cleaner --check` and apply
   `python-cleaner --fix --probe`. The bootstrap ebuild installed known-good
   CPython 3.14.10 files. Kill Arise with SIGKILL during the next consumer
   build. Preserve both checkpoints.
4. Move the repository offline. Resume failed at profile loading and the
   saved work survived. Restore it and run `python-cleaner --resume --probe`.
   The fixture compiled the extension with GCC. The isolated interpreter
   imported ssl, json and rescue_native. A fresh emerge pretend succeeded.
   All four saved hashes matched. The inactive 3.13 slot and files outside
   the tiny VDB were still reported for review. The missing ebuild belonged
   to a healthy consumer. Removal safety is tested separately in Go.

A second test stopped the namespace mid-build during a one-package install
with `--ask --jobs 1 --load-average 999`. The resume JSON preview showed
one verified action. With `--skipfirst` it showed zero. A nodeps preview
was unverified, onlydeps returned 2 and a conflicting load limit returned 1.
Declining the restored prompt preserved the checkpoint byte for byte.
Accepting installed the package, updated world and retired the checkpoint.
Abandoned build directories and log markers still need review after a kill.

We exported the resulting package with `quickpkg --gpkg`, removed its
Python payload in the fixture and reinstalled with `--usepkgonly`.
The file and world hashes matched. A second installation passed the new
metadata checks. That run exposed a completed checkpoint left by ordinary
installs. After the fix, we repeated the install alongside the original
interrupted checkpoint. Its bytes were unchanged and the separate progress
file was retired. A fresh install also retired its own checkpoint. Regression
tests retain progress on a failed world update.

For a final repair, we removed ssl.py and the extension with the interpreter
still present. Static inspection identified both owners. The cleaner restored
the library first and compiled the extension second. Both checkpoints were
gone, all four preservation hashes matched, the imports and emerge worked,
and static rescue inspection found no issues in five records.

## Binary trust and failure boundaries

The binpkg tests use temporary GnuPG keys, a signed GPKG and HTTP on
loopback. They test a wrong key, rotation, a concurrent cancelled transfer
and cache preservation. Other tests vary the advertised dependencies,
IUSE and lifecycle phases, and check selection of a compatible older build,
source fallback and binary-only refusal. Preflight and installation reject
a changed metadata digest before entering the merge. The digest describes
selection inputs. It cannot substitute for archive signature verification.
Portage-generated GPKGs installed successfully with zstd, gzip, bzip2, xz,
lz4, lzip, lzop and uncompressed payloads. Unsupported lifecycle hooks
still require source builds. This exercise does not cover production
binhosts or arbitrary third-party keys.

## Ten coupled choices

In the disposable amd64 repository, generate EAPI 8 ebuilds with SLOT 0,
KEYWORDS amd64 and LICENSE MIT under dev-python. For each i from 0 to 9
the client has one mandatory `|| ( dev-python/firsti dev-python/secondi )`
group. Substitute the decimal index for i. Each first package requires
bridgei, which pins sharedi to version 1. Each second package requires
sharedi version 2. All edges are RDEPEND. Only shared has two versions.
All other packages are version 1. None of these 51 versions were installed.

After indexing, pass client first, then the ten exact version 2 targets
in index order. Use `arise --pretend --json --complete-graph` and
`emerge --pretend --complete-graph=y` with the listed backtrack limits.

| Planner | Limit | Retries | Result |
|---|---:|---:|---|
| Arise 5a018c6 | 1 | 1 | Slot conflict |
| Arise 5a018c6 | 20 | 10 | Verified |
| Development Arise | 1 and 20 | 0 | Verified |
| Portage | 1 | 1 | Slot conflict |
| Portage | 20 | 14 | Slot conflict |
| Portage | 100 | 30 | Solved |
| Portage with the ten second providers requested first | 1 | 0 | Solved |

All successful plans selected the same 21 CPVs. We compared sorted CPVs
with a trailing newline. The order of independent actions can differ.
The counters reflect each resolver's own accounting. This is a constructed
example of a specific conflict, not a general comparison of world upgrades.
Arise uses the unique pins to order candidates through one mandatory
intermediate package. All choices still undergo normal plan validation.

For the six-choice Go fixture, run the same benchmark on each revision
with the fixture test file present in both trees.

```sh
go test ./internal/resolve -run '^$' -bench '^BenchmarkBridgeRepair$' -benchtime=5x -count=5 -benchmem
```

Median time fell from 4.44 to 0.97 ms, median allocation from 1,526,012
to 260,249 bytes per operation and retries from six to zero. The benchmark
requires verification and 13 install actions. The ten-choice regression
requires zero retries in direct, world, range and slot variants.

## Warm command budgets

Build both binaries with `CGO_ENABLED=0 go build -trimpath` using Go
1.27.3 on a Ryzen 7 PRO 4750U. Use the same installed database and index.

```sh
python3 scripts/compare-queries.py --base /path/to/5a018c6 --arise /path/to/new --db /path/to/index --only versions,state,history,best --rounds 9 --check-rescue
```

The script rotates launch order and drops one warm-up per tool. The new
optional check requires identical normalized results, at most half the
baseline median for state and at most 90% for history. These budgets are
relative to 5a018c6. Measured ratios were 0.38 and 0.72. Both Arise builds
also checked history status, CPV and duration for 100 matches in 10,000
synthetic merges. The other tools were compared by matched package names.
The state query checks four committed fields. Plain listings do less work.
The measurements include startup and exclude cold-cache and tail guarantees.
