# Rescue search effort

The [source repair planner](../rescue.md#choose-how-far-to-search)
uses the same independent build-order and final dependency checks at
each level. These development tests cover planning only.

## Fixture results

The first six cases have a modeled repair. The seventh requires a USE
flag that the profile masks. Quick found two of the six, normal three,
deep five and exhaustive six. All four rejected the masked repair.
The five-entry case failed on the previous master after 26 attempts.
With a coordinated trial deep needed two attempts, including the
initial failure. The default escalated and returned the five edits for
manual review.

| Fixture | Quick | Normal | Deep | Exhaustive |
| --- | ---: | ---: | ---: | ---: |
| Direct repair | 0.125 | 0.121 | 0.125 | 0.151 |
| One USE edit | 0.369 | 0.367 | 0.425 | 0.413 |
| Five USE edits | blocked | blocked | 0.845 | 0.876 |
| Two install stages | blocked | 0.506 | 0.584 | 0.566 |
| Three install stages | blocked | blocked | 1.171 | 1.216 |
| Four install stages | blocked | blocked | blocked | 2.001 |
| Profile mask | blocked | blocked | blocked | blocked |

Values are median milliseconds per verified plan from three runs of 50
iterations each on a Ryzen 7 PRO 4750U. The benchmark starts with
in-memory Gentoo package metadata. It includes graph construction,
resolution, intermediate state projection and validation. It excludes
scanning a host, opening the index, fetching and installing. The upgrade
fixtures require each preceding version to build the next one.

```sh
GOMAXPROCS=4 go test ./cmd/arise -run '^$' -bench '^BenchmarkRescueEffort$' -benchtime=50x -count=3
```

Additional tests exercise selecting the cheaper of two Python-style USE
choices, avoiding downgrades, keeping damaged file owners in a repair,
refusing contradictory settings and rejecting incomplete approvals.
A nested condition regression came from the Ceph trials. The resolver
assigned a dependency's `fortran` switch to Ceph. The corrected trace
uses only the condition declared by the requested package.

## Installed-system previews

A host with 1,292 installed records had 39 dependency findings across
13 packages. We ran each command once in the order shown, without any
package or policy writes.

```sh
arise --json --resolver-timeout=45s rescue plan --effort quick
arise --json --resolver-timeout=45s rescue plan --effort normal
arise --json --resolver-timeout=45s rescue plan --effort deep
arise --json --resolver-timeout=45s rescue plan --effort exhaustive
```

| Effort | Attempts | Wall seconds |
| --- | ---: | ---: |
| Quick | 2 | 1.21 |
| Normal | 2 | 1.22 |
| Deep | 6 | 1.93 |
| Exhaustive | 6 | 1.96 |

All four returned the same cleanup, stages and policy changes when
compared as sorted JSON. The proposed repair had 17 cleanup candidates,
four install actions, no policy edits and 11 outstanding manual findings.
The extra four checks could not drop a rebuild. No cleanup or rebuild
was executed. These single observations illustrate the additional work
on one machine. They are unsuitable for general speed comparisons.

In a separate deep preview, we sent SIGINT after the first verified
repair while the planner was checking for unnecessary rebuilds. It
returned the candidate for review, reported cancellation and exited 1
without an approval digest. The approval tests also reject a stopped
search even if its saved document has a matching digest.

## Why a targeted request can still fail

A deep `rescue plan =sys-cluster/ceph-20.1.1-r1` on the same host
finished nine attempts in 24.80 seconds and exited 1 without a plan.
The independent check identified an unsatisfied dependency on the
retained package `virtual/perl-CPAN-Meta-YAML-0.18.0-r8`.
[Ordinary install advice](USE_AND_REBOOT_2026-12-14.md) can leave an
existing problem unchanged. A verified rescue must satisfy dependencies
across the projected installation. Inspect `arise doctor deps` and the
untargeted repair plan before considering the requested installation.
