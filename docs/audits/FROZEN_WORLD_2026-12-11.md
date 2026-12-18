# Frozen world comparisons, December 11, 2026

The [December 17 recheck](../performance-results.md#planning-a-world-update)
found a different candidate set and a failed ordering check. The world
timings below apply only to the December 11 builds.

## Why the plans differed

Both package managers ran pretend updates against read-only copies of six
repositories, the selected profile, Portage configuration, installed package
database and world files. Arise indexed 37,768 entries from those copies.
The [samples and hashes](../evidence/FROZEN_WORLD_2026-12-11.json) identify
this snapshot separately from earlier workstation runs.

| Inputs | Arise | Portage 3.0.82.2 | Independent comparison |
|---|---:|---:|---|
| 1,292 installed records as copied | 155 actions | Failed | Inconclusive |
| Exclude eight damaged records from the copy | 156 actions | 132 actions | Both valid, 24 additional reinstalls |
| Also hide the old build markers on those 24 packages | 132 actions | 132 actions | Equivalent, zero action differences |

On the first run Portage rejected an unexpanded `${LLVM_MAJOR}` slot in
LLVM 19's PDEPEND and reported six Qt slot conflicts. Substituting just the
major version in a temporary view exposed the same error in Clang. Doing
that for both exposed a literal `${RDEPEND}` in LLVM. The read-only
`arise doctor vdb` scan found 17 malformed dependency fields across eight
installed packages, including a shell expression in libsoup. It never
evaluates the expressions.

Arise scheduled the Qt upgrades and a VLC rebuild for the changed Qt
subslot. Plan-impact validation found no new violations and counted 88
pre-existing issues still present. This result cannot establish the real
dependencies behind missing expansions. The cause of the damaged records
is unknown. No package was installed, removed or repaired on the host.

The second view excluded all eight affected records from a separate VDB.
Portage resolved Qt with one retry. All 132 Portage actions appeared in
the Arise plan. The comparator found 23 dependency metadata differences
after applying the plans. All 24 additional reinstalls had older
`ARISE_PHASE_ENV_ABI` markers. Arise rebuilds these packages because the
execution environment that produced them has changed.

In the third view both tools saw identical input with just those 24 marker
files overlaid by empty files. The extra reinstalls disappeared. Both
resulting states retained 86 pre-existing issues. These changes to the
test inputs isolate the policy difference. **Keep installed records and
build markers intact on real systems.** Use a matching backup or rebuild
from trusted sources to recover damaged metadata.

## Repair with all installed records

A second experiment retained all 1,292 records on a disposable copy. The
available VDB backups already had the same broken fields. A September 8
Gentoo repository snapshot had byte-identical ebuilds and matching cache
fingerprints, SLOT and EAPI for all eight packages. We previewed
`arise maintain vdb --fix --from-repo DIR` with `--pretend --save-plan`
and applied that plan with `--approve-plan`. The December repositories,
profile, world files and index stayed fixed for both solvers.

A checksum comparison found exactly the 17 reported dependency files
changed. All 145 incompatible build markers remained. A repeat check
proposed no further edits. A separate control injected a literal
`${DEPEND}` into Portage's healthy RDEPEND on another copy, restored it
byte for byte from the original VDB with `--from-vdb`, then repeated the
reconstruction. Both copies had identical VDB file contents.

| Repaired input | Arise | Portage | Independent comparison |
|---|---:|---:|---|
| All markers retained | 155 | 131 | 24 extra reinstalls, 23 dependency metadata differences |
| Only the same 24 markers hidden | 131 | 131 | Equivalent actions and final state |

The [field list and capture hashes](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/evidence/VDB_REPAIR_2026-12-11.json)
cover separate correctness runs. Both captures replayed byte for byte
offline with an empty executable search path. The timings still refer to the
earlier controls. Both repaired plans passed impact validation with 101
pre-existing violations apiece, up from 88 for Arise on the original
snapshot. A clean syntax scan cannot verify the historical dependency
graph. Reconstructed declarations cannot establish the original eclass
state, USE choices or library bindings. The [rescue procedure](../rescue.md#repair-installed-dependencies)
calls for rebuilding affected packages. No live VDB was changed.

The [follow-up audit](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/audits/INSTALLED_DEPS_2026-12-11.md) accounts for all 101
findings. The original measurements above describe the earlier validator.

## Conflict tests

The synthetic repository has a client with twenty independent any-of
dependencies. Each first backend needs version 1 of its own shared library.
The other backend needs version 2, which the world file pins explicitly.
With 20 retries allowed, Portage exhausted its budget and printed 61 partial
actions including competing versions in the same slot. Arise produced a
verified 41-action plan with no retries. With a budget of 100, Portage used
40 retries and agreed on all actions and the final state.

Arise checks exact world pins when ranking alternatives with unconditional
runtime requirements on a single-slot package. It retains the other
alternatives for fallback. Tests cover reversed world order, parallel
slots, blockers, conditionals and nested any-of groups. The resolver-only
benchmark fell from 33.18 ms and 20 retries to 2.92 ms and zero retries
(11.3×). Both builds used the same fixture and budget of 50, with ten solves
per sample. The earlier build predates the pin preference in `794329d`.

A separate slot fixture replaces a provider in slot 0, changing its
subslot from 1 to 2. Both tools rebuilt the installed consumer. In another
fixture a new package blocked an installed package. The old comparator
ignored the uninstall line and incorrectly rejected Portage's final state.
It now applies the exact installed removal and both plans validate.

## Warm command timings

| Equivalent plans | Arise | emerge | Median ratio |
|---|---:|---:|---:|
| Workstation control, 132 actions, three pairs | 1.382 s | 19.853 s | 14.37× |
| Twenty choices, 41 actions, five pairs | 46 ms | 1,647 ms | 35.80× |

The commands used `--pretend --update --deep --newuse --complete-graph`
on `@world` with budgets of 20 and 100 respectively. Arise emitted JSON
including the validation fixture. Portage emitted verbose uncolored output.
Each pair alternated which tool ran first. Wall time includes Bubblewrap
setup, startup and output. It excludes snapshot preparation, indexing,
subsequent comparison, download and installation. Every timed pair had
zero action differences and independently validated equivalent states.
Each capture replayed byte-for-byte with an empty executable search path.

Bubblewrap mounted copied inputs read-only, disabled networking and isolated
temporary and Portage cache directories. The run disabled news, buildpkg and
parallel fetch/install and used the invoking account for Portage cache
ownership. Three unreadable auxiliary files under /var/lib/portage were
absent from both views (config, preserved_libs_registry and repo_revisions).
The measurements cover this workstation and these fixtures. The first,
damaged snapshot has no matched speed ratio.

## Reproduction

On Gentoo with Bubblewrap and user namespaces available, run the isolated
Portage tests and the standalone Go benchmark from the repository root.

```sh
go test -tags=live_portage ./support -run '^TestFrozenWorldPortage$' -count=1 -v
go test ./internal/resolve -run '^$' -bench '^BenchmarkPinnedWorld$' -benchtime=10x -count=5
```

To capture a new comparison on an indexed workstation, use an unused output
directory. Captures contain installed metadata and policy. Keep them private.

```sh
go build -o ./arise-plan-compare ./cmd/arise-plan-compare
./arise-plan-compare --arise ./arise --deep --newuse --capture-dir ./world-capture --json
./arise-plan-compare --replay-dir ./world-capture --json
```

Replay requires a schema 2 capture. It checks the SHA-256 digest of each
input, revalidates both plans and recomputes the verdict without starting
Arise or Portage. Checksums detect mixed or modified files given a trusted
manifest. Older captures lack command outcomes. The separate
`--arise-state` and `--portage-state` options still supplement live runs.
An unresolved command remains inconclusive. Its partial actions are saved
in inputs.json for diagnosis and cannot certify a final state.
