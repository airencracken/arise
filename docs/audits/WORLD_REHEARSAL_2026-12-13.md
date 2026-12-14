# A 95-package world update with no version holds

On December 12–13, 2026, a disposable Gentoo amd64 guest completed the
[previously projected update](TREE_FOLLOWUP_2026-12-12.md#world-alternatives).
The guest built from source ebuilds offline, including ebuilds that install
upstream binaries. [The record](../evidence/WORLD_REHEARSAL_2026-12-13.json)
lists the actions, enabled USE digests, commit order and interrupted runs.
The original system's read-only rescue report matched its previous SHA-256
byte for byte.

## Setup and plan

The guest used Firecracker with KVM, a separate ext4 disk, a Linux 7.3
kernel, ten virtual CPUs and 12 GiB of memory. No network device was
attached. Repositories and the index were read-only. The package database,
configuration, source cache and package files were private copies. The test
used a custom init, root build workers, two package jobs and MAKEOPTS=-j8.
This setup does not reproduce a normal OpenRC boot, login, physical devices
or the host's permissions. The guest had eight pre-existing ELF findings.
Six came from unreadable files in the original copy, and two from missing
self-test files in older kernel source trees. Nine other inaccessible files
were supplied from local GPKGs after checking installed checksums.

Only the copy accepted the pending testing keyword move from
`sci-misc/llama-cpp` to `sci-ml/llama-cpp`. The initial `solve @world`
matched the saved cleanup, repair and world stages. Each mutation used
a separate preview and approval inside the guest. After cleanup and Perl
repairs, the following command previewed the world stage.

```sh
arise --oneshot --complete-graph --update --jobs 2 --pretend install @world dev-go/gopls:0
```

| Checkpoint | Installed records | Runtime dependency findings |
| --- | ---: | ---: |
| Original guest | 1,292 | 39 |
| Remove nine LLVM packages and eight virtuals | 1,275 | 5 |
| Repair four Perl packages | 1,275 | 0 |
| Commit 54 upgrades, 26 reinstalls and 15 new installs | 1,290 | 0 |
| Restore 80 replaced packages | 1,290 | 3 |
| Remove the 15 new installations | 1,275 | 0 |

## Three stops and recoveries

The first preflight stopped on linux-firmware because the guest lacked
`/etc/fstab`. Adding the guest's own root mount entry cleared the check.

1. After logrotate committed, SIGTERM produced exit 130. The next preview
   omitted logrotate. Two implicit Go consumer rebuilds had no merge type
   in the original preview. The retry labeled GitHub CLI and Arise as
   source builds. All remaining action fields, including prerequisites,
   matched apart from explanations. The reviewed 94-action retry matched
   again across reboot. Replaying the original projection with `acd9099`
   also matched those 94 actions including merge types. That fix also
   enforces binary-only policy on implicit repairs.
2. After another 75 commits, the guest kernel killed GCC's cc1plus during
   the RISC-V portion of LLVM 23. The retry added 24 GiB of swap inside
   the guest. The same 19 pending actions kept their versions, USE flags
   and remaining prerequisites. Genkernel moved behind four independent
   packages. Each prerequisite still preceded its consumer. LLVM rebuilt
   from the start. Commit `244facf` improves the compiler diagnostic.
3. Twelve more packages committed, including LLVM and Clang. OpenMP could
   not find `i686-pc-linux-gnu-clang`. The compiler existed in the directory
   advertised by the guest's generated ROOTPATH. The worker used only four
   fixed directories. A development binary with the worker fix resumed
   the seven remaining packages, including OpenMP and Firefox, without a
   compiler configuration change. Commit `e940a4e` includes additional
   checks for malformed paths.

The run started with `8b6ac2b`. It exercised multiple development builds.
A clean run of one release candidate remains untested.

## Installed state and reboot

All 116 journals committed. The resume file cleared. An offline comparison
of the four Perl and 95 world actions found zero differences in package
versions, repositories, slots, subslots and enabled USE flags. Both world
files were byte-identical. Eight protected configuration updates remained
for review.

After another guest boot, `doctor deps`, `doctor vdb` and `doctor llvm`
passed. The eight original ELF findings were unchanged. Clang 23 compiled
and ran C and OpenMP programs and produced an i386 object with its 32-bit
driver. The new llama-cpp record no longer required OpenMP 22.1. Go 1.27.5,
gopls 0.24.0, Firefox 153.9.0esr and the installed Arise 0.0.66 printed
their versions. Python 3.14.10 imported ssl. Firefox's graphical interface
was outside the test.

## Rollback

The first world set covered 80 predecessors. Inspection reported the change
from selected-source to repository-identity fingerprints and configuration
drift. The changed configuration files were versioned BusyBox and firmware
savedconfig files. Restoration used the reviewed drift digest. All 80
original records returned. The xorg-drivers metapackage had a legitimately
empty CONTENTS file, as it did before capture.

The 15 new slots remained installed. The restored providers left three
runtime findings for LLVM, Clang and clang-runtime in slot 23. A separate
removal review selected the exact additions in reverse plan order.
The initial refusal exposed two unsupported removal hook forms. Commit
`da1e748` recognizes the saved Gentoo Rust selector cleanup and the
kernel-source warning wrapper. Arise executed both through the installed
lifecycle. All 15 removals committed, Rust selected 1.98.1, and the
Portage configuration file hashes matched the original copy.

### Recovery storage

Each world attempt published a recovery set. The last three captured
the same package versions as the first, with **3,282,426,981 additional
logical bytes** of compressed archives. None of the 93 repeated packages
matched its first archive's SHA-256 digest. These figures sum artifact
lengths. Physical allocation and peak free space were outside the test.

| Actions pending | Packages covered | Archive bytes |
| ---: | ---: | ---: |
| 95 | 80 | 2,317,200,674 |
| 94 | 79 | 2,317,139,133 |
| 19 | 10 | 676,053,501 |
| 7 | 4 | 289,234,347 |

The verification preview after reboot accepted the first set. Verification
remained pending. The test did not prune recovery sets.

### Service data across upgrade and restore

A separate trial started from the repaired 1,275-record guest. Its
two-action preview matched the database actions in the world plan after
excluding explanations and prerequisites. Both servers ran as their own
users over private Unix sockets with disposable data directories. The
original servers stored the value `31337`. A PostgreSQL SELECT and a
Redis GET returned that value at every stage.

| Service | Seed | Upgrade | Restore |
| --- | --- | --- | --- |
| PostgreSQL | 18.6 | 18.7 | 18.6 |
| Redis | 8.6.7 | 8.10.2 | 8.6.7 |

Redis saved the original dataset and used `SHUTDOWN NOSAVE` after each
subsequent read. This checks access to existing data. Compatibility of
writes made by newer versions remains untested.

### Return to the original system state

Restoring the four Perl records and the 17 removed packages brought the
guest back to 1,292 records. After reboot, all 236 journals were committed
and `doctor rescue` reproduced the initial report byte for byte, including
39 dependency, two LLVM and eight ELF findings. Restoring the initial
state also restores its problems.

- `world` and `world_sets` matched. All 51,153 original payload paths
  tracked for the affected packages matched by regular file mode and
  SHA-256, symlink target or absence. Seven paths were absent at capture.
- Of 39,639 non-hidden VDB files, only `media-gfx/gimp-3.2.4/CONTENTS`
  changed. It omitted the three already absent `._cfg0000_` files for
  gimprc, sessionrc and toolrc.
- The comparison did not search for extra payload paths or compare
  timestamps, extended attributes or ownership across the filesystem.
  A separate check confirmed Redis configuration ownership of `75:75`.

## Replaying recovery capture

A follow-up on December 13 tested publication on the host using the
development archive reuse code at `a8b4086`. An unprivileged Go test read
76 of the 80 original installed package trees into a private temporary
recovery store. Redis, OpenSSH, HPLIP and Minetest had inaccessible paths
and were excluded. The initial capture took 70.194 seconds. Omitting
logrotate, the first completed package, left 75 packages for each retry.

The [package list and raw timings](../evidence/RECOVERY_REUSE_2026-12-13.json)
include the initial capture and all six attempts. Each publication changed
the plan digest and selected-source fingerprint
using synthetic values. Fresh captures ran without a previous set ID.
Reuse runs referenced the first signed set. Timing included reading the
installed files, checking their evidence, archiving or linking, verifying
the staged artifacts, signing and publishing. A separate read verified
each published set outside the timed region.

| Attempt | Mode | Seconds | Archive bytes shared with initial set |
| ---: | --- | ---: | ---: |
| 1 | Fresh | 44.404 | 0 |
| 2 | Reuse | 7.864 | 2,278,770,017 |
| 3 | Reuse | 7.820 | 2,278,770,017 |
| 4 | Fresh | 52.546 | 0 |
| 5 | Fresh | 59.384 | 0 |
| 6 | Reuse | 37.947 | 2,278,770,017 |

Median publication time fell from 52.546 to 7.864 seconds, a factor of
6.68. The final pair overlapped repository checks. System load and cache
state varied. Each reused file shared the original inode. The manifests
and status files still take space. This replay kept installed records and
payloads unchanged between attempts. It measures the capture step only.
Real merges can change directory metadata and reduce reuse.

A separate fixture restored a retry set after removing the original set.
Changes to file contents, presence, mode and installed metadata forced
fresh capture. Archive corruption and invalid signatures stopped publication.
The new rollback preview was tested with parallel slots, a retained
consumer, missing and replayed receipts, direct world selections and ELF
consumers. The original guest run predates receipt tracking.
