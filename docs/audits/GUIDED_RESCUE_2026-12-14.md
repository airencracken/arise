# Guided repair on a copy of a blocked Gentoo system

On December 14, a development build after 0.0.67 repaired all 39 installed
dependency findings in an isolated copy and kept both older kernel source
trees. The live machine received no package or policy changes.

## What blocked the repair

On the same 1,292 installed records, commit `4eb9499` returned an unverified
`rescue plan` and no `solve @world` solution. This smaller preview exposed
the failure in the independent plan check.

```sh
arise --pretend --oneshot --complete-graph install virtual/perl-CPAN-Meta-Requirements:0
```

The resolver included age, gopls and github-cli because their installed
build metadata recorded Go 1.27.3 and Go had already advanced to 1.27.5.
The audit could find no reason to rebuild those tools for a Perl repair.
The revised resolver checks historical build bindings for requested
consumers, including selections expanded from world. It still considers
stale runtime bindings across the graph and checks reverse bindings when
a provider changes in the proposed transaction. The independent check is
unchanged. The smaller preview now passes with just four Perl actions.

## Guided run

We used a network-isolated Bubblewrap root with a private VDB, world,
configuration, journal, backup directory and writable copies of the affected
package trees. System tools, kernel sources, repositories and the index were
mounted read-only. Four unrelated documentation files were inaccessible
during copying. Every original payload path in the recovery set was present.
The live journal was inaccessible to the test account, so approval checks
and all package operations ran in the copy.

The starting `doctor rescue` report matched the live read-only scan.
We compared `arise --pretend --json rescue` with the planned removals,
installs and backup list, then approved `arise rescue` in a terminal.
It backed up 21 packages before the first change.

| Checkpoint | Installed records | Installed dependency findings |
| --- | ---: | ---: |
| Before repair | 1,292 | 39 |
| After removing eight retired virtuals and nine LLVM 19 packages | 1,275 | 5 |
| After three reinstalls and one upgrade | 1,275 | 0 |
| After restoring the recovery set | 1,292 | 39 |

The rebuilds covered Getopt-Long, perl-Module-Load and perl-parent.
The upgrade was perl-CPAN-Meta-Requirements. All 21 operations committed.
`doctor vdb`, `doctor deps` and `doctor llvm` passed. Nine unreadable
files and two missing kernel self-test objects still required review.
Another guided run with a missing index reported these checks without
asking to index or change packages.

## World previews

The 70 actions projected for the final world stage matched the actions
from `arise --json solve @world` after repair, comparing ordered action
records without reason text. The proposal stayed in existing slots and
held Firefox at 153.6.0.

A separate read-only configuration copy moved the existing `~amd64`
entry for `sci-misc/llama-cpp` to `sci-ml/llama-cpp`. The resulting
92-action world preview had no holds and included llama-cpp 1.1.1,
OpenMP 23.1.6 and Firefox 153.9.0. Neither world update was executed.
Review [the package move](../stuck-updates.md#find-the-first-blocker)
before deciding whether a testing preference should follow it.

## Rollback checks

`recover plan-rollback` predicted the original 39 dependency findings.
The restore preview listed the same 21 packages with no drift or blockers.
After `recover restore-set`, all 42 journal entries were committed.
We checked 39,630 non-hidden VDB files, 4,010 original package files and
symlinks, and both world files. Regular file SHA-256 hashes and modes
and symlink targets matched the baseline. The original JSON rescue report
matched byte for byte. A fresh preview produced the same cleanup, repair
stages and backup list.

This checks the recorded paths in the fixture. It does not establish
service health, ownership fidelity or bootability. The guest shared the
host kernel. The same-boot `--pretend recover verify-set` correctly refused
to mark the set verified.

## Complete graph timing

To compare successful previews, we explicitly selected all three Go tools
alongside the Perl target. This is a performance control, not a recommended
repair command.

```sh
arise --json --pretend --complete-graph --oneshot install \
  app-crypt/age dev-go/gopls dev-util/github-cli virtual/perl-CPAN-Meta-Requirements:0
```

Both static builds used the same system and index. After one warm-up per
build we alternated first position over eight pairs. The JSON documents
were identical after excluding timing and allocation counters. All seven
actions verified. Elapsed time includes process startup and Python JSON
decoding. The table gives medians.

| Measure | 4eb9499 | Revised |
| --- | ---: | ---: |
| Elapsed, ms | 812.6 | 813.2 |
| Complete graph, ms | 28.73 | 26.73 |
| Resolver allocations, rounded | 252,666 | 245,300 |
| Resolver bytes allocated | 17,213,432 | 16,621,720 |

The resolver skips parsing installed dependency fields that cannot contain
a recorded slot binding. Overall command time was effectively unchanged.

| Samples in run order, ms | Values |
| --- | --- |
| Earlier elapsed | 805.6, 814.7, 842.2, 799.1, 811.4, 813.8, 811.4, 817.5 |
| Revised elapsed | 809.8, 856.2, 807.2, 804.7, 824.3, 813.4, 813.0, 815.4 |
| Earlier complete graph | 33.23, 27.85, 28.50, 26.91, 33.90, 28.95, 26.61, 30.06 |
| Revised complete graph | 26.65, 28.74, 26.40, 25.70, 26.93, 26.64, 26.80, 27.38 |
