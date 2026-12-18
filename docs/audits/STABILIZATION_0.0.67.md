# Arise 0.0.67 validation

On December 13–14, 2026, one static amd64 candidate drove a complete
offline Gentoo update, interruption and recovery. The runner checked the
binary against SHA-256
`39585a1408cbf53b57313af3cbbf65295e5e8fdd627e631b873b8795e9c039c9`
at every boot. The package built **inside** the guest was still 0.0.66,
the version in the frozen overlay.

## Update and restart

The guest repeated the [95-action plan](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/audits/WORLD_REHEARSAL_2026-12-13.md)
on a fresh private copy. It used Firecracker with KVM, ten vCPUs, 12 GiB
of memory, a Linux 7.3.0 kernel and an ext4 disk. The guest had no network.
The repositories and index were read-only. Source builds ran as root with
two package jobs. The resumed run used 24 GiB of guest swap.

SysV init ran OpenRC sysinit, boot and default. Default started D-Bus
and local. The guest omitted physical console and hardware-clock services.
It used a private fstab, hostname and build configuration, with the pending
llama-cpp keyword move applied. This setup tests headless startup. It does
not exercise a desktop or the host's physical devices and ownership.

1. The initial `solve @world` matched the saved cleanup and both install
   stages. Removing 17 packages reduced dependency findings from 39 to five.
   The first Perl unpack failed because the fixture lacked Gentoo's sandbox
   configuration. Supplying the missing files and resuming all four pending
   repairs cleared the remaining findings.
2. The reviewed `--oneshot --complete-graph --update --jobs 2 install @world
   dev-go/gopls:0` plan passed preflight. SIGTERM just after logrotate
   committed produced exit 130. The 94 pending actions matched across restart,
   including merge types and prerequisites, excluding reason text.
3. The update finished with 54 upgrades, 26 reinstalls and 15 additions.
   An offline VDB comparison checked all 99 actions including the Perl
   repairs. Package versions, repositories, slots, subslots and enabled USE
   flags matched. Both world files were byte-identical. Eight protected
   configuration updates remained for review.
4. After reboot, VDB, dependency and LLVM checks passed on 1,290 installed
   records. Eight pre-existing ELF findings remained. Clang 23 built and
   ran C and OpenMP programs and produced an i386 object. Python 3.14
   imported ssl. Go, gopls and Firefox printed their versions.

## Recovery under real changes

The first recovery set captured 80 predecessors in 2,317,209,060 archive
bytes. The resume set covered 79 in 2,317,137,584 bytes. Only firefox-l10n
and xorg-drivers shared the original inodes and digests. The other 77
archives were fresh. These are logical sizes. The [75-package replay](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/audits/WORLD_REHEARSAL_2026-12-13.md#replaying-recovery-capture)
kept the installed trees unchanged and measured a 6.68-fold median speedup.
Allow room for a full new capture after actual package changes.

The original set's signed receipts matched exactly the 15 new installs.
`recover plan-rollback` projected three dependency findings on restore
and zero after removing the additions. The restore used an explicit
drift digest after checking the BusyBox and linux-firmware savedconfig
changes and the difference in repository fingerprint scopes.
All 80 records returned. The xorg-drivers metapackage had an empty
CONTENTS file both before and after restore. The three predicted findings
appeared.

Both before and after restore, the planner withheld uninstall targets
because the new gentoo-sources slot matched a direct world selection.
The test checked the externally booted kernel, existing source slots
and source symlink before reviewing a separate uninstall preview for
exactly the 15 additions in reverse plan order.

| Service | Before | After update | After restore |
| --- | --- | --- | --- |
| PostgreSQL | 18.6 | 18.7 | 18.6 |
| Redis | 8.6.7 | 8.10.2 | 8.6.7 |

Both services started as their own users over private Unix sockets.
Each read the original value `31337` at all three stages. This checks
existing disposable data. Redis used NOSAVE after the initial seed.
The test does not establish downgrade compatibility for new writes.

## Return to the starting state

Removing exactly the additions cleared all three dependency findings.
Restoring the Perl and cleanup sets returned the guest to 1,292 records
and reproduced its original JSON rescue report byte for byte, including
39 dependency, two LLVM and eight ELF findings. All 232 journals were
committed. The host's separate read-only report was unchanged.

- Both world files and all 51,153 tracked package paths matched by
  regular file mode and SHA-256, symlink target or absence. Seven paths
  were absent at capture.
- One of 39,639 non-hidden installed metadata files differed. GIMP's
  CONTENTS no longer listed three already absent configuration updates
  for gimprc, sessionrc and toolrc.
- Redis configuration ownership was 75:75. The comparison did not scan
  for extra payload files or compare all owners, timestamps or extended
  attributes. Recovery sets were retained without marking them verified.

## Compatibility and interruptions

In a separate disposable root, 0.0.67 previewed and restored a signed
bzip2 recovery set made by the released 0.0.66 binary. The original
payload returned and the installed database check passed. In the other
direction, 0.0.66 rejected manifests containing either `additions` or
`original_capture`. Keep a copy of 0.0.67 to read those sets.

The six-package `scripts/check-parallel-resume.py` test also passed
two interruptions and a final resume with two build workers.
