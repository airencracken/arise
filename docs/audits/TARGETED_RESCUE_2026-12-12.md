# Targeted cleanup and rescue planning, December 12, 2026

The feature was tested at `60d2704` against a Gentoo amd64 workstation.
Its 1,292 installed records yielded 39 dependency
findings, two LLVM target failures and two missing files in old kernel source
trees. The unprivileged scan also reported nine unreadable files. These
were kept separate from actionable package damage.

## Results

| Read-only check | Result |
| --- | --- |
| Request just LLVM and Clang in slot 19 | Both retained for installed consumers |
| Request the newest installed kernel sources | Retained for world |
| Request the full list of 19 exact versions | Arise and emerge selected all 19 |
| Run automatic source planning with no supplied targets | Same 19 candidates, then four Perl actions |
| Recheck installed dependencies after simulated cleanup | 39 findings reduced to five |
| Independently validate the resulting source plan | Zero projected runtime dependency findings |

The candidates were nine LLVM 19 packages, eight empty virtuals and two
superseded kernel source packages. The simulated source plan upgraded
virtual/perl-CPAN-Meta-Requirements and reinstalled perl-core/Getopt-Long,
virtual/perl-Module-Load and virtual/perl-parent. The planner used package
relationships and available slots. It was given no names for this run.

The same JSON plan was produced using a private copy of installed metadata,
world selections and the repository index. Both runs used the host profile
and inspected the host filesystem. A second private VDB copy omitted only
the 19 proposed versions. A fresh `doctor deps` on its 1,273 records found
five problems across four packages. A fresh `rescue plan` returned the same
four actions and no further cleanup. The original VDB metadata and world
fingerprint and the complete `doctor rescue` JSON matched after testing.
No installed packages were changed.
A successful projection cannot establish whether locally built software
uses an old slot or whether a rebuild will fix a damaged payload.

## Measurements

Each command ran in a fresh process with a warm filesystem cache. After one
warm-up, the order alternated over five timed runs. Elapsed wall time includes
startup and output. The [samples and targets](../evidence/TARGETED_RESCUE_2026-12-12.json)
record milliseconds and the exact installed versions. The two cleanup
previews were compared as sets of selected versions. No claim is made about
identical ordering, unrestricted cleanup, cold caches or removal performance.

| Command | Median |
| --- | ---: |
| `arise --pretend --json depclean` with 19 exact targets | 604 ms |
| `emerge --color=n --pretend --verbose --depclean` with the same targets | 7,052 ms |
| `arise --json rescue plan` with no targets | 1,193 ms |

## Checks and limits

The full `make test` suite, `make vet`, and race runs for `./cmd/arise`,
`./internal/graph` and `./internal/planvalidate` passed. Synthetic tests
cover changed selections, mixed slot and repository constraints, alternatives
guarded by USE, cycles, malformed linkage, protection of retained consumers
and withholding incomplete plans. No live removal, rebuild, reboot, fresh
stage3 installation or release validation was attempted.

The measured binary was built with CGO disabled, trimpath and stripped
symbols. The [rescue guide](../rescue.md#preview-targeted-cleanup) describes
how to review a plan. The original package state remains available for future
read-only comparisons.
