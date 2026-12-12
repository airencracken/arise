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

## Execution and rollback

A follow-up exercise used an isolated Bubblewrap root with a writable
copy of the installed records and affected payloads. Repositories and
the index were mounted read-only, networking was disabled and the Perl
distfile was cached. The nested environment used a single mapped user
and disabled userpriv. This tests package state transitions. It cannot
establish host bootability, service behavior or privileged file access.

| Checkpoint | Installed records | Dependency findings | LLVM | Missing ELF files | Unreadable |
| --- | ---: | ---: | ---: | ---: | ---: |
| Copy before execution | 1,292 | 39 | 2 | 2 | 9 |
| After 19 removals | 1,273 | 5 | 0 | 0 | 9 |
| After four Perl repairs | 1,273 | 0 | 0 | 0 | 9 |
| After restoring all 23 originals | 1,292 | 39 | 2 | 2 | 9 |

The first run used digest approval. The copy lacked `/etc/sandbox.conf`,
so the first source unpack failed after cleanup. Arise stopped and marked
the original set failed. After copying the missing sandbox configuration,
a new preview and approval applied the remaining four repairs. Individual
`doctor deps` and `doctor llvm` checks passed. The original resume queue
and world file matched the host copies.

The original set remained usable. Previewing and running `recover restore-set`
restored all 23 original versions. The SHA-256 of the complete JSON
`doctor rescue` output was identical on the original host, on the initial
copy and after rollback
(`1044e9535d9d22e9992751cb5679a4f3e1850c6593d60663b49bf1c5b5f0baf9`).
That comparison covers the report. It does not establish byte identity of
the filesystem. The absent kernel files stayed absent and their ownership
records survived rollback.

A second run used `--pretend --save-plan` followed by `--approve-plan`
on the restored copy. Both stages completed in one invocation and the
resulting rescue report matched the first repaired report. All 1,273 VDB
records passed validation. The separate advisory about 140 older Arise
build markers remained outside the repair scope.
The second restore reproduced the baseline report again. Reusing the earlier
approval after rollback with a different job count failed the digest check.
The report stayed unchanged.

The final development build passed `make test`, `make vet`, race checks for
the CLI, recovery sets and plan validation, and the documentation checks.

## World update experiment

A development build after 0.0.66 ran these read-only checks on the same
1,292 installed records. The global options were `--json --resolver-timeout
40s`. The final `doctor rescue` report matched the saved JSON byte for byte.

| Check | Result |
| --- | --- |
| `why llvm-core/llvm:19` | Two runtime references and eight build or install references. The path through pciutils included a choice of lld providers. |
| `simulate --remove llvm-core/llvm:19` | 39 to 41 runtime findings. lld and llvm-toolchain-symlinks lost providers. Four additional build requirements failed. |
| `simulate --disable-use ssl` | 38 installed packages changed in memory. Runtime findings rose from 39 to 53. |
| `solve --keep llvm-core/llvm:19` | No verified automatic repair. Even after targeted cleanup the index lacked an LLVM 19 recipe. |
| `solve --no-removals` | No verified automatic repair under that constraint. |
| `simulate @world` | 94 actions, 39 to 40 runtime findings, six historical build bindings affected. Exit 1. |
| `solve @world` | One dependency-valid projection. 17 removals, four Perl actions and 70 world actions. Exit 0. |

The new runtime failure was `sci-ml/llama-cpp-0.7.0` requiring
`llvm-runtimes/openmp:0/22.1=`. The audit also rejected the justification
for the proposed gopls action. Adding the consumers as targets left
llama-cpp broken. Holding OpenMP alone could not satisfy the Clang 23
runtime pulled in by Firefox.

The verified projection restricted already installed packages to existing
slots. After relaxing redundant holds it kept Go 1.27.3 and Firefox
153.6.0. Go would still rebuild at that version. The 17 cleanup candidates
were nine LLVM packages and eight virtuals. The world search starts from
runtime dependency damage, so it omitted the two old kernel source trees
identified by the separate file scan.

These are metadata projections. No build, removal or configuration change
was attempted during this experiment. The holds could defer important
updates. A successful dependency check cannot show whether a build would
succeed or whether the resulting binaries would work.
