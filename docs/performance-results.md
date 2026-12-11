# Performance

Publish speedups only for equivalent normalized results from identical
repository/profile/configuration/VDB/world inputs. Retain cache state, command
options, tool/source identity, hardware, repeated samples and failed attempts.
The [benchmark format](../misc/PERFORMANCE.md) records wall, CPU, I/O and
process-tree memory without shell-wrapper overhead.

## Rescue and extraction, December 11, 2026

The [rescue audit](audits/RESCUE_2026-12-11.md) measured a 2.48× speedup
for warm Python inventory and 3.62× for extraction of a decoded tar image.
The [raw samples](evidence/RESCUE_2026-12-11.json) cover separate workloads
and baselines. Neither measures an entire system repair.

## Follow-up search and planning audit, December 11, 2026

| Warm workload | Arise `7d54641` | Arise `1aced10` | Portage 3.0.82.2 |
|---|---:|---:|---:|
| Firefox search | 37.2 ms | 36.2 ms | 796.7 ms |
| dev-python brief search | 147.1 ms | 109.3 ms | — |
| app-arch packages depending on dev-lang/python, names only | 2,122.6 ms | 32.4 ms | — |
| Firefox names and descriptions, names only | 1,806.5 ms | 767.4 ms | — |
| Nano reinstall preview | 397.9 ms | 388.7 ms | 2,185.0 ms |
| Deep world update preview | 1,519.4 ms | 997.8 ms | — |

These are process wall-time medians from five runs after one excluded
warm-up per command. The runner rotated tool order and captured output
with color disabled and `FEATURES=-news`. The machine, November 18 index,
repositories, profile and world file match the earlier audit below. Both
builds used the same installed package database. The
[follow-up samples](evidence/PERFORMANCE_FOLLOWUP_2026-12-11.json) include
commands, source revisions, hashes and comparator results. These timings
cover searches and pretend commands only.

All four searches produced byte-identical output between Arise builds.
The dependency search now checks the versions of name matches directly,
avoiding a second scan of the entire index. It returned the same eight names
**65.5× faster**. Decoding records in parallel batches of 512
sped up the full description search by **2.35×**. An earlier prototype
retained the entire scan in memory and was excluded. The ordinary Firefox
search changed by less than a millisecond. Portage found the same seven
package names with different output fields.

The Nano reinstall preview was **5.62× faster than Portage** with equivalent
validated final states. Separate JSON runs of both Arise builds produced
identical actions, plan hashes and state hashes for Nano and world. Cumulative
solver allocation fell from 226.4 MB to 116.2 MB for world and increased from
2.55 MB to 2.66 MB for Nano. These counters measure bytes allocated over a
solve and do not measure peak memory.

Indexing package USE rules, scheduled replacements and installed packages
reduced median world preview time by **34%**. The comparator again accepted
the Portage comparison as `valid-divergence`. Arise included the 131 Portage
actions plus 24 reinstalls. The comparator also recorded 23 dependency
metadata differences. We did not retime Portage for this distinct world plan.

## Search and planning audit, December 11, 2026

| Warm workload | Runs per tool | Arise `cdba3bb` | Arise `dea9afe` | Portage 3.0.82.2 |
|---|---:|---:|---:|---:|
| Firefox search | 5 | 320.9 ms | 38.5 ms | 795.3 ms |
| Firefox names only | 7 | 16.7 ms | 14.0 ms | — |
| dev-python brief search | 5 | 748.2 ms | 144.9 ms | — |
| dev-python count | 7 | 733.9 ms | 14.5 ms | — |
| Nano update preview | 5 | 1,107.9 ms | 363.1 ms | 2,142.6 ms |
| Nano reinstall preview | 5 | 1,165.9 ms | 418.7 ms | 2,244.5 ms |
| Deep world update preview | 3 | 4,120.3 ms | 1,514.5 ms | 21,107.4 ms |

Each cell reports median elapsed time from process launch through exit. The
runner excluded one warm-up per command, rotated tool order, captured output
and disabled color. Both static Arise builds used the same local copy of the
November 18 index on a Gentoo amd64 workstation with a Ryzen 7 PRO 4750U.
Portage used the local repositories. All commands read the same host profile,
configuration and installed database. Portage news bookkeeping was disabled
after an initial read-only filesystem error. The
[raw evidence](evidence/PERFORMANCE_AUDIT_2026-12-11.json) includes arguments,
samples, input revisions, hashes, validation results and excluded probes.

### Equivalent results

Arise `dea9afe` was **5.36× faster** than Portage on the direct Nano
reinstall preview. The comparator verified equivalent final states
with one source reinstall each. All three Nano update previews were empty.
The Firefox searches returned the same seven category/package names.
Both Arise builds produced byte-identical output for all four search cases.
The brief and count queries each matched 2,069 packages.

The name index lets Arise narrow the VDB scan and count unfiltered matches
without decoding package metadata. The solver now parses dependencies for
selected versions and reuses parsed expressions within a solve attempt.
In a separate verified JSON world preview, cumulative solver allocations fell
from 830 MB to 227 MB. These figures measure allocation volume. Peak memory
and package build and installation times were outside this audit.

### World plan differences

The baseline proposed 156 actions. The candidate removed a redundant second
slot of `media-libs/gexiv2` by applying GIMP's upper and lower bounds together.
The other 155 actions retained their order. Only GIMP's prerequisite list
changed. Arise and Portage agreed on 131 actions, including all 113 upgrades.
Arise also planned 24 same-version reinstalls for packages carrying phase ABI
2, 3 or 4. The current worker uses ABI 8. Independent validation accepted
both plans as `valid-divergence`. The world row reports elapsed times for
different plans, so it has no equivalent-work speedup ratio.

A separate `xz-utils` preview failed on both measured Arise builds. Two
retained Python versions had an unexpanded `${RDEPEND}` in their build
metadata. Commit `c51fa9c` limits verification of retained packages to
dependencies required in the final state. The fixed preview matched Portage's
one upgrade and the verified world plan hash stayed unchanged. The table
identifies the builds actually timed.

## Search and planning audit, November 17, 2026

| Warm workload | 0.0.55 median | Candidate median |
|---|---:|---:|
| Firefox names only | 0.015 s | 0.017 s |
| dev-python search, 2,067 results | 1.651 s | 0.873 s |
| Nano JSON update preview, zero actions | 1.775 s | 1.480 s |
| Text world update preview, 83 actions | 3.120 s | 2.937 s |
| JSON world update preview, 83 actions | 3.696 s | 3.347 s |
| Synthetic search, 10,000 packages | 12.889 s | 0.790 s |

Each CLI median covers five pairs after one warm-up pair on a Ryzen 7 PRO 4750U
running Gentoo linux/amd64. Each process opened the same local copy of the
November 6 index and read the workstation's installed packages and policy.
The order alternated by pair. Both static binaries used a warm filesystem cache.
Search stdout matched byte for byte. The two text plans differed only in the
reported duration. JSON comparisons included actions, ordering, verification
and approval hashes and excluded only timing and allocation counters.
The separate in-memory Go benchmark used three single-iteration samples per
implementation. The [individual samples and command arguments](evidence/PERFORMANCE_AUDIT_2026-11-17.json)
identify both sources, binaries and index sidecars.

Broad search spent 34% of sampled CPU time populating dependency fields.
The candidate reuses preferred metadata from name lookups and walks recorded
dependency edges to build reverse dependencies. Install planning skips reverse
edges and CPV lookup maps used by graph queries. A JSON preview hashes the
same policy and package state once. Execution still captures the per-file
digests used to detect concurrent changes.

The world solver still took 1.70 s and allocated 329 MB on this workload.
The release profile attributed 34% of sampled CPU time to background garbage
collection. This audit covered warm local searches and previews. Cold startup,
building packages and merging files require separate measurements.

### Comparison with emerge on theshire

| Workload | Arise | emerge | Results (Arise / emerge) |
|---|---:|---:|---|
| Firefox name search | 0.016 s | 0.709 s | 7 packages |
| dev-python/py prefix search | 0.606 s | 2.866 s | 389 packages |
| Nano update preview | 1.768 s | 2.168 s | 0 actions |
| Nano reinstall preview | 1.824 s | 2.202 s | 1 action |
| Full dev-python category | 1.075 s | 11.859 s | 2,067 / 2,068 packages |
| Deep world update preview | 3.820 s | 15.252 s | 83 / 55 actions |

Medians are from five alternating pairs after a warm-up pair per workload.
The audit candidate and Portage 3.0.82.2 read the same profile, world file,
installed database and repositories. Arise used its warm local index.
Portage ran with news bookkeeping disabled. Search comparisons checked full
category/package names. Plan comparisons checked package versions, slots,
repositories, merge types, actions and effective USE flags reported by emerge.

The full category search differed by one installed package,
`dev-python/ensurepip-wheels`, whose ebuild was absent from all the repositories.
Only emerge included it. The 55 shared world actions matched. Arise additionally
selected 28 same-version reinstalls for packages carrying execution ABI 2, 3
or 4. The 0.0.55 worker uses ABI 8. The differing rows show elapsed times for
each command without an equivalent-work speedup claim.

The [paired samples, commands and input revisions](evidence/EMERGE_COMPARISON_2026-11-17.json) include the
two mismatches and the installed ABI of each extra world action.

## 0.0.42 stabilization measurements

| Warm workload | Arise median | Portage median | Speedup |
|---|---:|---:|---:|
| Nano update, one action | 1.584 s | 6.032 s | 3.81x |
| Coreutils build-only reinstall, one action | 1.597 s | 3.831 s | 2.40x |

Five paired runs after one warmup used frozen inputs on one Gentoo workstation;
both cases required action parity. These are workload measurements, not general
performance guarantees. Cold-cache and broader system budgets remain open.

The separate [world-update audit](audits/WORLD_UPDATE_AUDIT_2026-10-11.md)
reduced a blocker-loop plan from over four minutes to 5.29–5.33 seconds versus
Portage's 28.38–28.63 seconds. Both final plans passed independent validation;
Arise retained four additional required Perl rebuilds, so this is classified
plan divergence rather than an identical-action speedup claim.

## Method and boundaries

Resolver normalization includes CPV, slot/subslot, repository, action, merge
type and effective USE. Query/index workloads compare sorted results. Rejected
or incomplete commands are failure evidence, never successful timing samples.
Read-only Portage comparisons disable news bookkeeping. Separate warm, cold
and incremental trials; define budgets and noise before optimizing.

Dependency-aware parallel preparation with serialized commits is implemented,
as are source installed lifecycle execution, durable journals and fault-injected
recovery. General Portage execution parity is not claimed. Required binary
lifecycle hooks remain an explicit source-fallback/rejection boundary.

The [0.0.42 review](reviews/2026-10-11-stabilization-release.md) records scope.
The [0.0.7 measurements](evidence/RELEASE_0.0.7_PERFORMANCE_2026-07-29.json)
remain historical evidence, not current release numbers. See the
[workload matrix](../BENCHMARK_MATRIX.md) and [remaining work](../PUNCHLIST.md).
