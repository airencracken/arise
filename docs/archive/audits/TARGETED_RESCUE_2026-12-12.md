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
symbols. The [rescue guide](../../rescue.md#preview-targeted-cleanup) describes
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

## Constrained world rehearsal

A new disposable Bubblewrap root reproduced the 1,292-record report
above byte for byte. It used a private writable VDB, package files,
configuration, build directories and caches. The index, repositories and
kernel sources were read-only. Build workers had no network access.
The exercise used one mapped user without userpriv. Protected files
and service data were incompletely represented, and set-id bits were
stripped. This copy cannot test host privileges, services or bootability.

The initial development binary was built from `d0a3748`. The rehearsal
also exercised the recovery compression and action classification changes
described below. All mutation approvals came from fresh install or removal
previews in the copy. The `solve` report itself did not authorize anything.

| Checkpoint | Observed result |
| --- | --- |
| Fresh `solve @world` | Same 17 cleanup targets, two version holds and ordered four and 70 action stages as on the original system |
| After exact removals | 1,275 records and five runtime findings. Both remaining stages matched the initial projection. |
| After the four Perl builds | Zero installed dependency findings. The solver still proposed the same 70 actions and two holds. |
| Ordinary update preview | Matched the projected order, versions, slots, repositories, USE and prerequisites with temporary masks in the copy |
| Recipe and policy preflight | All 70 passed once the copy had an empty fstab describing its lack of persistent mounts |
| First update attempt | No world package committed. Recovery capture stopped on an unreadable Redis file. |
| Retry from the checkpoint | Saved the 70 original packages and committed logrotate. A deliberate SIGTERM produced exit 130. |
| Resume preview | Only logrotate was marked complete. The remaining 69 matched the pending order, versions and USE. |

The temporary masks held Go 1.27.3 and Firefox 153.6.0 and excluded
additional slots of already installed packages. Only the copy used those
masks. The two missing kernel files and nine unreadable files remained
outside the dependency repair. The copy lacked access to several original
files. Nine Redis, OpenSSH and HPLIP files were populated from same-version
local GPKGs after checking their digests against installed CONTENTS.

The interrupted update exposed a disagreement in action labels.
`dev-libs/libutf8proc` moved from 2.11.3 to 2.12.0. Its old Arise build
marker caused a shallow dependency traversal to label this a reinstall.
Resume classified the explicit target as an upgrade. The fixed resolver
agreed on **45 upgrades and 25 reinstalls** with unchanged package choices.

The resumed operation committed nine more packages, including xz-utils
and rsyslog, without rebuilding logrotate. Redis needed an ownership
change that the single mapped user could not perform. The checkpoint
contained 60 pending packages and all 31 journals were committed.

Budget for additional disk usage on resume. The original 70
and remaining 69 package plans had different selected-source fingerprints.
The signed sets each occupied about 2.1 GiB. None of the 69 overlapping
archive digests matched across the two sets.

### Interruption and rollback

The test continued on two independent copies at ten completed world
actions. The offline Firecracker guest used KVM, a private ext4 image and
a Linux 7.3 kernel. It had real UIDs and GIDs, including Redis at 75:75.
The guest used the same checkpoint and verified the ordered remaining
actions against the approved plan, excluding explanations and prerequisite
lists. Redis installed successfully. The guest needed the usual device
links for Bash process substitution and local XML catalogs for PostgreSQL.
An unexpected interruption while building PostgreSQL and strace forced
filesystem journal replay. The old saved plan remained protected from
overwrite and a fresh preview matched all 59 pending actions.

Chrome exposed two install helper defects. Its ebuild passes a relative
destination to `dosym`. Arise now anchors it at the image root, as checked
against Portage for EAPI 7 and 8. After that fix, the final two builds
(GIMP and Chrome) completed. Inspection found that compressing
`google-chrome-stable.1` left a broken `google-chrome.1` link. The worker
now updates aliases and chains whose targets it actually compressed.
A separate same-version reinstall of Chrome 159.0.8154.58 in the guest
verified that `gzip -t` succeeded through the new `google-chrome.1.gz`
link. The old dangling alias was gone.

All 70 world actions committed. The resume checkpoint cleared and all
91 journals were committed before the extra Chrome test. For the four
Perl repairs and 70 world actions, the installed versions, repositories,
slots, subslots and USE flags matched the previews. Both world files
were unchanged. Across 1,275 records, `doctor deps` and `doctor vdb`
reported zero findings. Eight protected configuration files still needed
review. The broader rescue scan reported 119 ELF findings, including 110
paths from five Rust toolchains absent from the guest, three kernel
self-test files and six executable or ELF header issues. The guest
had only a subset of the host files and permissions. These results do
not establish service health or a clean full-system rescue scan.

The guest restore preview flagged the repository fingerprint scope
change and a configuration change. Comparing `/etc/portage` with the
other copy showed the rehearsal masks and new versioned `savedconfig`
files for BusyBox and Linux firmware. The first check stopped before
mutation. The next used the reviewed drift digest. Restoration of the
60 packages to the ten-action checkpoint took 5 minutes 14 seconds.

All 60 original package records were present. Across the two copies, 910
selected VDB files and both world selection files matched byte for byte.
The comparison covered identity and USE, recorded dependency fields,
CONTENTS, ELF metadata, counters, build times and compressed environments
where available. Both old `savedconfig` files matched, Redis configuration
had ownership 75:75, all 152 journals were committed and the rescue
report still showed the same 119 ELF findings with no dependency issues.
The set remained pending verification. This test used two overlapping
rollbacks, one from completion and one from the interruption checkpoint.
It did not test a single restore from completion to the original host state.

On the first copy, the operator saved the interrupted checkpoint outside
the root and checked for active journals. The test restored the original
70-package set, removed the temporary masks, then restored the four and
17 package sets. The two source sets required approval for the difference
between selected-source and repository-identity fingerprints. The cleanup
set needed no drift approval. Runtime findings returned to zero, five and
39 respectively. With the original read restrictions, the final rescue
report matched the 1,292-record baseline byte for byte. With the three
substituted executables readable, the corresponding permission errors
were absent. All three sets remained pending verification. This exercise
did not reboot the restored root or verify its services.

The first rollback matched the world selections and all 50,413 original
payload paths checked for presence, file content, regular-file mode and
symlink target. The comparison did not check ownership, timestamps,
extended attributes or additional paths outside the original list.
Of 39,639 non-hidden VDB files, 201 differed. Rebuilding metadata changed
some ELF ABI labels and recorded the captured HPLIP configuration as a
package default. A regression test reproduced loss of an edit during a
second restore. Recovery now keeps the original package checksums for
matching paths and the captured bytes of metadata such as
`NEEDED.ELF.2` and `environment.bz2`. The merge still decides which
paths are owned, including protected updates.

Replaying the same 91 restores on the already rolled-back copy with
the fix left one VDB file different. GIMP's `CONTENTS` omitted three
`._cfg0000_` entries absent at capture. No pending files were recreated.
All 50,413 tracked paths, world selections and the baseline rescue report
still matched. All 213 journals across the two passes were committed.

### Recovery capture measurements

A missing external bzip2 executable blocked capture before the first
commit in a regression test. Recovery sets now use the built-in zstd
encoder. Standalone XPAK creation keeps its existing default.
The table shows median elapsed time over three calls per codec to
`CreateRecoveryArtifact` on copied installations, alternating the first
codec between pairs. The measurements include generating and publishing
one archive. They exclude set publication, builds and restoration.

| Original installation | bzip2 | zstd | bzip2 bytes | zstd bytes |
| --- | ---: | ---: | ---: | ---: |
| dev-debug/strace-7.2 | 204 ms | 47 ms | 1,351,892 | 1,350,183 |
| app-editors/vim-core-9.2.1125 | 3,322 ms | 689 ms | 11,951,362 | 12,922,391 |

The recovery manifest digest was identical across all six captures of
each installation. The larger vim-core archive illustrates the size
tradeoff. These timings are local examples on a working system.
