# Reproduce an installed dependency problem

Use [rescue_lab.py](../../scripts/rescue_lab.py) to preserve an installed
package database before repair. It needs Python 3.10 or later on the
analysis machine and an Arise binary with schema 1 JSON diagnostics.
A mounted target needs neither. Use an idle system or a read-only
filesystem snapshot. Stop any package jobs first.

## Standalone rescue binary

Run `make test-rescue-launch` on the Gentoo setup described under
[Five-step upgrade rehearsal](#five-step-upgrade-rehearsal). To check only
the read-only path with an existing static binary, run
`python3 -B scripts/rescue_launch.py --detached-only ./arise`. This needs
Python 3 and Bubblewrap with user namespaces on the test host.
Both `make test-recovery` and `make test-rescue-launch` include
`make test-rescue-query`, which checks dynamic queries after losing
directory access and verifies execution errors stop the phase.

The [launch fixture](../../scripts/rescue_launch.py) exposes two runners
for other tests. Both take an executable and a directory as `Path` objects.

- `detached_runner(binary, target)` mounts the target and rescue media
  read-only, sets `ROOT` and the VDB path, and exposes no host tools.
  Call `run = detached_runner(binary, target)`, then
  `run(["--json", "doctor", "rescue"], expected=1)` for a damaged target.
  The fixture checks the report with a missing Python launcher, a dangling
  link, and an executable stub. This checks file inspection only.
- `standalone_runner(binary, root)` needs a writable, disposable root from
  `prepare` in `scripts/check-parallel-resume.py`. It launches from a private
  directory and masks installed copies of Arise. After indexing the fixture,
  call `run(["install", atom], loss="replace")` or use `loss="unlink"`.
  The test fails if the requested event never fires at `src_prepare`.
  The sample checks dynamic version queries in two workers, the installed
  payload, and the VDB. It uses real Gentoo build tools with userpriv off.

Run `make test-rescue-userpriv` as root in a disposable Gentoo guest with
`runuser`, Portage sandbox, and a `portage` account. This checks both worker
UIDs, a writable home, and a query through a helper inside a directory the
worker cannot traverse. A skipped test fails this target.

## Legacy keepdir markers

Run `make test-keepdir-upgrade` with the Gentoo setup below. This
[fixture](../../scripts/check-keepdir-upgrade.py) recreates the four
`svxlink` marker pairs in a disposable root. It checks that a file with
local data stops the transaction, then resumes after the fixture restores
the empty marker. Both an upgrade and a same-version reinstall must keep
the existing inodes, retire the old names, and record the current ones.
To test a checkpoint from 0.1.4, run
`python3 -B scripts/check-keepdir-upgrade.py ./arise /path/to/arise-0.1.4`.

## News migration rehearsal

Use `make test-news-plan` with the Gentoo setup below. The
[test](../../scripts/check-news-plan.py) installs a fixture, checks a
versioned package instruction, and runs an exported review script. It
checks manual stops, rejects changed articles, world, and policy, and
compares installed records and read markers before and after review.

## Git upgrade rehearsal

Run `make test-git-rescue` with Git and the same Gentoo setup as the
five-step test below. The [fixture](../../scripts/check-git-rescue.py)
installs version 1 and commits versions 2 and 3 in succession. Only
version 3 remains at HEAD. Its build dependency blocks the direct upgrade.
The test checks the preview's two exact targets and commits, the branch,
the worktree, the installed version, the payload, and world selections.
It saves a local mirror, trims the active checkout to HEAD, and checks that
an offline preview stops at the shallow boundary. With `--fetch` the plan
must match the original and leave the checkout shallow. The test builds
version 2 from a detached clone and version 3 from the original
checkout, with fresh plans and approvals, then checks the final VDB.
This exercises synthetic recipes in a disposable root. It cannot establish
the safety of arbitrary historical commits.

Run `go test ./internal/githistory -run TestFetchHTTPS` to exercise
Git's upload-pack service over local TLS with a remote branch that has
advanced since the clone. No public network access is required.

## Five-step upgrade rehearsal

Run `make test-long-lived` on an amd64 Gentoo development machine with
Python 3, Bubblewrap, unprivileged user namespaces, Bash, GCC, and the
usual build tools. This runs real package operations in an isolated,
temporary root with read-only system tools and a synthetic repository.
It copies the host's glibc environment and sandbox and linker configuration.
The target requires no network. A passing run prints five `PASS` lines.

1. Select a package in world, install it through a world update, and
   verify that `arise history changes` has a baseline with no differences.
   Edit its protected configuration and save data for the installed program.
2. Change profile and move the package. Check that the report identifies the
   old USE rule and the applicable news item without running its shell text.
   Repair the installed name and world selection using reviewed plans.
   Check that an empty world preview
   warns about a skipped update. Run the suggested exact preview, verify
   the proposed USE rule change, move one rule, and merge a new setting
   while keeping the local edit.
3. Skip from version 2 to 6. Interrupt the build and check for saved progress.
   Verify that the comparison still shows version 2 leaving the index
   and version 6 entering it.
4. Preview and resume the upgrade. The fixture sets
   `ignore-previously-merged=yes` so unchanged defaults need no second
   answer. Check that the checkpoint is gone.
5. Run the installed program, verify the selection, effective flags,
   settings, and data, and install and remove a separate one-shot package.
   Verify native history, the Portage log, and the installed version change
   since the last uninterrupted update. Require two consecutive
   complete world previews without installs, removals, or deferrals.

To reboot between steps, first run `make build`. Supply a static
Firecracker binary, a compatible kernel with virtio block and ext4,
a clean ext4 Gentoo tools image, its existing coordination lock file,
and a directory containing `bin/busybox`, `bin/sh`, and any required
`lib64` runtime. Use a host with KVM access and `mke2fs`.

```sh
python3 -B scripts/check-long-lived.py ./arise \
  --firecracker "$FIRECRACKER" --kernel "$KERNEL" \
  --tools-disk "$TOOLS_IMAGE" --tools-lock "$TOOLS_LOCK" \
  --init-tools "$BUSYBOX_ROOT"
```

The guest mounts the tools image read-only and keeps a fresh 3 GiB
temporary disk across five distinct boots. Each boot must pass its own
step and shut down cleanly. This exercises a minimal init and a small
workload. For a stage with its own init system, use the next test.

## Seven boots with OpenRC or systemd

Start with a trusted amd64 stage3. Verify its signed DIGESTS with the
Gentoo release key and supply the SHA512 for the archive itself. The runner
checks that digest again before boot. Use a static Arise build, an x86-64
Firecracker kernel supporting the guest init system, and a static Firecracker
executable. The host needs KVM, Bubblewrap with unprivileged namespaces,
Python 3.11+, Git, e2fsprogs, and dynamically linked BusyBox, GNU tar, and xz.
Use a private output path that does not yet exist.

```sh
make build
python3 -B scripts/check-stage-boots.py ./arise \
  --kernel "$KERNEL" --firecracker "$FIRECRACKER" \
  --layout openrc-splitusr --stage "$OPENRC_STAGE" --sha512 "$OPENRC_SHA512" \
  --output ./openrc-run --keep
python3 -B scripts/check-stage-boots.py ./arise \
  --kernel "$KERNEL" --firecracker "$FIRECRACKER" \
  --layout systemd --check-resolved --stage "$SYSTEMD_STAGE" --sha512 "$SYSTEMD_SHA512" \
  --output ./systemd-run --keep
```

An initial setup guest unpacks the stage. Each of the next seven boots
uses the same private 6 GiB ext4 disk with no network or host shares.
The guest runs the earlier five-step workload in a chroot with its own
package database, using the stage's binaries and runtime libraries.

- Boot 1 moves both Python dispatchers into a backup on the guest itself.
  Boot 2 requires Python and emerge to fail and Arise to refuse a repair
  without backup files. The service approves only the test repair, compares
  the restored files, and runs Python and emerge on every remaining boot.
- Boots 3 and 4 interrupt and resume the ledger upgrade.
- Boots 5 through 7 exercise a generated Git repository with a backport.
  Version 5 needs exactly 4 to build, and 4 needs at least 3. Check the exact
  targets and commits for 3, 4, and 5, then replan the remaining route after
  each reboot. Each step has a fresh install approval using a prepared
  fixture tree. Version 5 must read the installed version 4 payload during
  `src_compile` and record it. Check the payload, package records, and world
  selection. Rerun the ledger to verify its USE flags, data, and protected
  settings after each install, then require two idle world previews.

The optional `--check-resolved` requires an active systemd-resolved, its
UDP listener on 127.0.0.53:53, and a successful localhost lookup on each
boot. Omit it for systems using a different DNS service.

Read `boot-0.log` through `boot-7.log` for the serial consoles. A successful
run writes `result.json` with boot IDs, input hashes, Git pins, installed
versions, and solver attempts after a read-only filesystem check.
`--keep` retains the final `guest.img` with the test service disabled.
Keep it private and clone it before further experiments.
The package workload uses synthetic recipes. Keep the image to run the
[Gentoo snapshot test](#upgrading-across-gentoo-snapshots) next.

### Reproduced on 31 December 2026

Both amd64 stages (`openrc-splitusr` and `systemd` from
`20261231T001550Z`) passed seven distinct boots on Firecracker 1.17.0 and
Linux 7.3.0. Python 3.14.10 and Portage 3.0.83 ran again after restoring
two missing dispatchers. Both guest disks passed `e2fsck -fn`.

The fixture commits version 2 after 3 to simulate a backport. With a
minimum build dependency of 4, the old exhaustive preview proposed 2, 3,
4, and 5. Searching shorter paths first saved one build and its approval.
With an exact dependency on 4, the old resolver rejected the upgrade.
Both guests now install 3, 4, and 5 with that exact dependency. The three
successive previews took 11, 3, and 1 solver attempts.

Firecracker exposed no RTC in this setup. On a private OpenRC disk without
`rtc0`, the runner disables transfers to and from the hardware clock and
keeps the VM's initial time. It checks the guest clock against the host on
every boot. Restoring the last shutdown time with `swclock` moved the
clock back nearly two weeks in the first trial.

On systemd the local DNS listener failed with
`ENOPROTOOPT` on `SO_BINDTOIFINDEX` when the kernel omitted
`CONFIG_NETDEVICES`. Enabling it restored the listener and localhost
lookup on the same guest without adding a network interface.

## Upgrading across Gentoo snapshots

Use `scripts/check-stage-snapshots.py` to run a real package upgrade
against the stage's own installed database and profile. The script exports
two complete trees from trusted local `gentoo-mirror/gentoo` repositories.
A single clone containing both commits works for both arguments.

| Snapshot (UTC) | Commit | Source archive |
| --- | --- | --- |
| 8 September 2026 | `3430e87f642e91da24f04d0ad39a332bc5cd14dd` | `pv-1.10.4.tar.gz` |
| 30 December 2026 | `f5bbf96581b8564f45ee4420f5c5e1c199a9dd85` | `pv-1.12.7.tar.gz` |

Place the two source archives in `$DISTDIR`. The runner checks each size
and SHA512 against the corresponding Gentoo Manifest. For a base older
than both snapshots, verify the signed DIGESTS for the amd64 OpenRC stage
`20260906T170102Z` and pass its tarball as `$SEPTEMBER_STAGE`. The runner
also checks that archive against the pinned digest.

```sh
python3 -B scripts/check-stage-snapshots.py ./arise \
  --kernel "$KERNEL" --firecracker "$FIRECRACKER" \
  --september-repo "$SEPTEMBER_REPO" --december-repo "$DECEMBER_REPO" \
  --distfiles "$DISTDIR" --september-stage "$SEPTEMBER_STAGE" \
  --guest ./openrc-run --guest ./systemd-run --output ./snapshots --keep
```

For a smaller run, supply just the September stage or one `--guest`.
Each guest runs concurrently with two vCPUs and 3 GiB of memory. Use the
same Arise binary as the seven-boot test. The script clones each retained
disk, attaches one read-only repository per boot, and runs offline.

1. Install `sys-apps/pv` with a local `ncurses` USE rule on the September
   tree. Check the executable against a known payload.
2. Reboot with the December tree, verify the old installation, refresh the
   index, and upgrade. Approve only the expected single source package.
3. Reboot again. Verify the payload, local rule, installed USE flags, and
   world selection. Require an idle targeted update. Compare repeated
   `-puDN @world` previews before and after reboot and collect Portage's
   package list on the same disk.
4. On the September stage, check that the pinentry and account previews
   update both install tools without rebuilding their parents. Check the
   account against recorded dependencies and `@changed-deps` separately.
   The expected selections are independent of Portage's results.

Each layout gets serial logs and a `result.json` after a clean filesystem
check. Compare `only_arise` and `only_emerge` for package-version differences.
The lists omit ordering and USE differences. The two targeted approvals
are automated. The lab never applies a world plan. Full world upgrades
and service data migration remain [open](../../PUNCHLIST.md).

On 31 December 2026, all three layouts passed. Each installed 1.10.4,
upgraded to 1.12.7, and needed no further action for `pv`. The local
`ncurses` choice survived without another edit. See the
[world plan comparison](../compatibility/DIFFERENCES.md#world-updates-across-repository-snapshots)
for the remaining differences.

## Capture

Run from the Arise checkout as a user who can read the metadata.
Choose a private directory outside any repository.

```sh
mkdir -p -m 700 "$HOME/arise-lab" &&
python3 -B scripts/rescue_lab.py capture "$HOME/arise-lab"
```

For a mounted root, append `--root /mnt/gentoo`. To pin a trusted static
binary, put `--arise /absolute/path/to/arise` before `capture` or `replay`.
The last line of output names a new, private directory. Set `LAB` to it.

```sh
LAB="$HOME/arise-lab/rescue-REPLACE"
python3 -B scripts/rescue_lab.py replay "$LAB"
arise --vdb-dir "$LAB/root/var/db/pkg" --json doctor deps
```

A successful replay can reproduce a broken state. The underlying
`doctor deps` command returns 1 when it finds problems. The lab checks the
JSON, exit status, installed record count, affected packages and individual
findings. It rejects a partial scan, changed evidence or different results.

## Experiment on a copy

Keep the baseline and its `manifest.json` intact. Make an independent
working copy with no hard links back to the baseline.

```sh
work=$(mktemp -d "$HOME/arise-lab/trial.XXXXXXXX") &&
cp -a --reflink=auto "$LAB/root" "$work/root" &&
arise --vdb-dir "$work/root/var/db/pkg" doctor deps
```

Inspect the exact consumer's `RDEPEND`, `PDEPEND` and `REQUIRED_USE` and
the providers' versions, slots, subslots and USE flags. Change one input
in the trial at a time. Compare the entire report and check whether new
violations appeared. A metadata edit can demonstrate a hypothesis. It
cannot repair an ABI or rebuild an installed file.

## What the capture proves

The script copies an allowlist of installed fields, including `CONTENTS`,
plus `world` and `world_sets` when present. It hashes those files twice on
the source and checks the copy. It compares `doctor vdb` and `doctor deps`
on the two databases. This detects ordinary concurrent changes without
taking a package-manager lock. It cannot guarantee an atomic point in time.

Treat the result as private. Package choices, paths, USE flags and file
digests can identify a machine. Keep raw captures out of Git and public
bug reports. Reduce a finding to synthetic package records before sharing.

The capture excludes installed payloads, shell environments, ebuilds,
configuration, repositories and journals. It cannot boot or validate
runtime files. Never point a mutating command at the live system using
only `--vdb-dir`. That option selects a database, not a complete root.

For resolver experiments, separately freeze the profile, repository
revisions, configuration policy and index. For transaction and boot tests,
recreate the failure in a disposable guest, snapshot its disk and compare
recovery against the untouched snapshot. Never boot a writable host disk.

## Check the repair in a guest

Use separate copies of the same bootable image for the released binary
and the candidate. Keep the original image read-only. Disable networking
and host directory sharing. A focused guest needs the affected programs,
their libraries, a trusted control build and the exact repair inputs in
addition to the captured records. Missing unrelated payloads invalidate
a whole-system health check in such a guest.

1. Boot the untouched copy. Match the saved diagnostics and reproduce the
   failed operation. Run the same operation with the control build.
2. Review the exact repair plan. For an IUSE reconstruction, compare the
   two ebuild copies and include the trusted repository cache and eclasses.
   Approve only the reviewed digest inside the disposable guest.
3. Check the changed fields, unchanged USE selections and the full set of
   remaining findings. Preview the same repair again. Expect no actions.
4. Reboot the same disk. Repeat both diagnostics and the workload. Check
   filesystem integrity offline and verify the original image checksum.

For a portable example, run the following in the checkout.

```sh
go test ./cmd/arise -run 'TestDoctorGroupsUndeclaredProviderFlags|TestLLVMRebuildEvidenceSurvivesMetadataRepair'
go test ./internal/planvalidate -run TestProviderFlagGapsRespectInstalledConstraints
```

These fixtures exercise the diagnostic decisions without a VM. A passing
fixture cannot establish that a compiler can produce an object file.

## Separate metadata from a working compiler

Run these checks as an ordinary user inside a trusted, disposable guest.
Choose the broken and control slots from the guest.

```sh
arise --json doctor deps
arise --json doctor llvm
arise --pretend rescue verify clang:19
arise --json rescue verify clang:19
arise --json rescue verify clang:22
```

Save exit codes and JSON before the repair, after restoring declarations,
after replacing the compiler and after reboot. Compare the individual
findings as well as the provider groups. Restoring declarations should
leave missing targets detectable. A compiler repair must pass the same
native workload that failed originally. Compare the exact enabled target
list with the slot's `llvm-config --targets-built`. Test a second target
with a freestanding object file if that backend was requested.

On December 17, 2026, we tested that sequence in a disconnected guest
with an LLVM and Clang 19.1.7 build. We built the drivers and libraries
directly with CMake, using matching prebuilt table generators. The guest
copied the compiler, libraries, headers and target list onto its scratch
disk. With the build disk detached after reboot, the same slot passed
native C and C++ tests and produced AArch64, eBPF, RISC-V and WebAssembly
objects. Both target warnings cleared. The installed dependency report
matched the report before compiler replacement byte for byte. This checks
the compiler in isolation. The Gentoo ebuild transaction remains untested
in this rehearsal.

## Interrupt a metadata repair

Use a fresh writable copy for each case. The following regression tests
run without a guest and need no access to a live VDB.

```sh
go test ./internal/journal -run TestRollbackAfterCommitDirectorySyncFailure
go test ./internal/moveinst -run TestRecoverInterruptedMetadataWrites
go test ./cmd/arise -run 'TestMaintainVDBReportsInterruptedOperationBeforeNoOp|TestRescueDoesNotDeferDamageOnReinstalledPackage'
go test ./internal/planvalidate -run TestProviderConflicts
go test ./internal/rescueverify
```

For the reboot test, instrument a disposable build only. Terminate the
process after writing both records but before publishing the commit.
Reboot. A retry must point to the active transaction even if both files
already look correct. Interrupt rollback after restoring one entry.
Reboot, recover with a normal binary and compare both original files and
the complete dependency report. A second rollback must do nothing.
Retry the reviewed repair and verify the result after another reboot.

Repeat with a failed directory sync after publishing the commit. Before
restoring any entry the journal must durably record that recovery is
active. In a separate trial, terminate immediately after the commit
rename. If the commit survives reboot, recovery must leave it intact.
A process kill followed by a clean guest reboot does not test power loss.

## Check the package checkpoint

On a Gentoo test machine with Bubblewrap, GCC and `script`, build a static
binary and run the following disposable-root checks as an ordinary user.
The fixtures bind system tools read-only and use a temporary package database.

```sh
CGO_ENABLED=0 go build -o ./arise ./cmd/arise
python3 -B scripts/check-parallel-resume.py ./arise
python3 -B scripts/check-parallel-resume.py ./arise --worker-loss
python3 -B scripts/check-parallel-resume.py ./arise --precommit-loss
python3 -B scripts/check-parallel-resume.py ./arise --commit-loss
```

The first check interrupts two builds after their prerequisites finish,
then verifies six installs and the final world selections. The second loses
a compiler worker. The last kills the coordinator while the committed
package is in `pkg_postinst`. Expect both replay and resume cleanup to
refuse that checkpoint. Inspect the installed files and the unfinished
hook before deciding how to proceed.

### During package removal

```sh
python3 -B scripts/check-parallel-resume.py ./arise --removal-loss
```

This kills the coordinator in `pkg_postrm`, after both the payload and
installed record disappear. The test checks that uninstall, cycle analysis,
and recovery-set previews refuse the incomplete state. A real restore must
also refuse it and preserve the active journal. Explicit journal rollback
must recover the files, installed record, and world selections byte for
byte. Both previews must then work.

### Rehearsing an eleven-package removal

We ran two tests on a private copy of a split-usr OpenRC guest with
1,290 installed records. The 11 package names came from a workstation
cycle preview. The guest had newer Vim and Firefox versions and a rebuilt
Subversion. Both tests used the versions installed in the guest.

- **Interrupted removal.** After VLC, qqc2-desktop-style, and gentoo-syntax
  committed, a test build sent itself SIGKILL just before the vim-go
  journal commit. After reboot, the ordinary binary refused uninstall,
  cycle analysis, and restore previews. We rolled back the unfinished
  journal, restored the original set, and rebooted.
- **Complete removal.** We saved and approved a fresh plan, removed all 11
  packages, checked that their records were absent and world was unchanged,
  restored the set, and rebooted.

After each restore, 1,723 files and symlinks matched by content or target,
owner, group, and mode. We also compared nine metadata fields per package
and the world file. Both `doctor vdb` and `doctor deps` found zero errors.
The 106 older build markers remained advisory. Vim, Firefox, and Subversion
answered version queries. PostgreSQL and Redis returned their saved test
values. We then ran `recover verify-set`.

The guest shut down cleanly between boots. This test covers removal and
restoration. It does not simulate sudden power loss.

### When a saved hook is missing

A separate split-usr OpenRC clone had 1,293 installed records and 39
dependency findings. The 11-package uninstall preview succeeded, but
Firefox 153.6.0 had an older Arise environment without hook bodies.
Its stored recipe inherited `llvm-r1`. The current Rust eclass also
loaded `llvm-r2`, so `pkg_postrm` failed after the removal committed.

We restored the signed set. All 1,822 payload and metadata comparisons
matched, including file contents, symlink targets, owners, and modes.
World and the rescue report matched the baseline. With the development
fix, repeating the approved request failed before the first removal.
The journal list and payload were unchanged.

For a separate experiment in that guest, we mounted a frozen September
Rust eclass read-only for the removal boot. All 11 packages then left
cleanly. After rebooting with the current tree, the ordered list of
242 proposed actions matched the projection. This tests a particular
archived eclass on a disposable copy. Mixing repository snapshots on a
live system can change other packages’ behavior.

### Resume with a library held back

Run `make test-resume-provider` in the same Bubblewrap setup. The
[test](../../scripts/check-resume-provider.py) reproduces a Subversion
rebuild that needs the installed libutf8proc subslot during removal.
The fixture offers a newer library and gives the installed one an old
Arise build marker. The world update retains the library, then stops
while rebuilding its consumer.

The preview must preserve the checkpoint and contain only the saved
consumer. An explicit request to replace both must still show the
phase conflict after the action list. On resume, the fixture checks
the provider from `pkg_preinst`, `pkg_prerm`, and `pkg_postrm`, then
checks the final slot binding, world selections, and checkpoint cleanup.

### Resume a workstation upgrade after reboot

On the same clone, the 242-action plan passed recipe and policy preflight.
The rollback backup then stopped before the first commit. Cyrus SASL
recorded `/lib/systemd` as a directory. Another package owned the link
from that path to `../usr/lib/systemd`. The development build now archives
those service files under `/usr/lib/systemd` and leaves the link with its
owner. The [restore test](../../internal/recoveryset/upgrade_restore_test.go)
checks both the service and the link.

With the fix, Arise saved the backup and committed logrotate. We sent
SIGTERM after the checkpoint and got exit 130. After reboot, the queue
was byte-identical. The 241 remaining actions matched the saved preview,
apart from explanatory text. Arise resumed with the original recovery set.

Two more interruptions exposed [Portage compatibility gaps](../compatibility/PMS.md#check-configure-and-make-arguments).
After 52 commits, Cyrus SASL called `docinto` without arguments. After
two more commits, Python rejected a native build with `--host` but no
`--build`. The development build now accepts the reset and defaults an
unset `CBUILD` to `CHOST`. Both retries kept every pending action and
prerequisite, even when independent builds changed order. The first
preview retained 189 actions and 572 prerequisites. The second retained
187 actions and 570 prerequisites.

Cyrus SASL 2.1.28-r7 and Python 3.14.10_p1 both installed and finalized
in the clone. In a separate test with the Manifest-verified Python 3.14.10
source, configure failed with `--host` alone and succeeded with matching
`--host` and `--build`.

BusyBox then installed `/etc/portage/savedconfig/sys-apps/busybox-1.36.1-r5`.
The next commit stopped because the configuration tree had changed.
The file matched BusyBox’s recorded checksum. After reboot, all 184
remaining actions and 479 prerequisites matched. The retry committed
`ca-certificates`.

After 46 more commits, `rust-bin-1.99.1` linked its documentation
directory into `/opt` inside the image. Arise refused to install files
through that link. The [regression test](../../internal/phaseproto/staging_test.go)
checks the relative link and rejects redirects outside the image for
EAPIs 7–9, with and without Prefix. After reboot, all 138 remaining
actions and 288 prerequisites matched. Arise 0.1.1 installed and finalized
`rust-bin-1.99.1` on the retry. All 138 remaining actions completed,
including Firefox and Chrome. The transaction exited 0, cleared its resume
file, and left the world file unchanged.

After reboot, the VDB check found no invalid records among 1,309 packages.
PostgreSQL and Redis returned their seeded values. Vim exited successfully,
Firefox and Subversion reported their versions, Python imported SSL, and
Clang 23 compiled a program that ran. A verified deep world preview had
zero actions and zero deferred updates.

The dependency check still exited 1. All 39 findings matched the original
report individually. The rescue report had one fewer ELF finding and no
new findings. A clean world preview does not imply a healthy installation.

Three protected OpenRC scripts still sourced a removed helper at shutdown.
After reviewing the diffs, we used `arise dispatch-conf` on `localmount`,
`netmount`, and `mount-ro` under `/etc/init.d`. The mount errors cleared.
We rebooted again and repeated the checks with the packaged 0.1.2
binary. The two services retained their data, all 39 dependency findings
still matched, and the world plan again had no actions or deferrals.
The guest lacks a hardware clock, so the separate clock warning remained.
Review pending init scripts before rebooting.

### Distinguish savedconfig output from policy changes

On a separate OpenRC server clone, an EAPI 8 package used Gentoo’s
`save_config` in `src_install`. Upgrading it from version 1 to 2 replaced
its versioned settings and installed a dependent in the same approved
plan. After reboot, both file checks passed, world was unchanged, and
all 300 installed records passed VDB and dependency checks.

A second fixture wrote an unrelated `package.use` file in `pkg_postinst`.
Arise named the changed path and stopped before installing the dependent.
After moving the edit aside, we reviewed a fresh one-package resume plan
and approved it. All 302 records passed both checks. Run
`go test ./cmd/arise -run '^TestMutationGuardSavedConfig$'` for the
[regressions](../../cmd/arise/savedconfig_guard_test.go), including
rollback, redirected files, local edits, and changed file modes.

To check repeated interruptions yourself, save the preview before
retrying. Run the following from a source checkout on the test system.

```sh
umask 077
arise --json --pretend --resume >before.json
```

If that retry stops, check the journals first. Once the transaction
has stopped and no journals need recovery, compare the saved queue and
next preview. Use the same root and options throughout. Substitute the
actual checkpoint path if you changed it.

```sh
arise recover status
cp /var/tmp/arise/resume checkpoint.json
arise --json --pretend --resume >after.json
python3 -B scripts/check_resume_plan.py before.json checkpoint.json after.json
```

The [checker](../../scripts/check_resume_plan.py) compares source-only
resume plans with distinct ROOT package versions. It rejects ambiguous
commits, changed preview options, missing actions, and invalid dependency
order. Review and approve the new plan separately.

### Resume a dashboard install

Run `make test-explore` on Gentoo with Bubblewrap and Python 3.11 or
newer. The [terminal test](../../scripts/check-dashboard-recovery.py)
queues a USE edit, two installs, and a removal. It changes policy and
installed records between preview and confirmation, checks that stale
approvals fail, and cancels the final removal.

The interruption test starts in a second disposable root with Charlie
installed. It sends SIGTERM to the approved installer after Alpha commits
and Bravo starts compiling. It checks that the default CLI can resume
Bravo alone and that the reopened dashboard proposes no further world
builds. The local test runs without rebooting.

On December 29, 2026, we also ran the test across three OpenRC boots in
Firecracker. We kept the same fixture directory on a private disk and
ran one function from the script per boot.

| Boot | Check | Observed result |
|---|---|---|
| 1 | `interrupt(root)` | Two committed journals for Charlie and Alpha. Only Bravo remained in the checkpoint. World was still empty. |
| 2 | `resume(root)` | The CLI verified a one-build plan and applied it by digest. World gained Alpha and Bravo. Charlie remained installed. |
| 3 | `verify(root)` | Three committed journals, matching ELF files and CONTENTS, no checkpoint, an empty dashboard queue, and zero world builds. |

Each reboot used a clean shutdown. This exercises a process interruption
with durable storage. It leaves sudden power loss untested.

### Before the journal commits

Run `--precommit-loss` from a checkout matching the binary. The script
builds an instrumented executable with a temporary Go overlay. Only the
test executable sends itself SIGKILL during `app-misc/bravo`. The script
builds two variants to interrupt the coordinator on either side of the
finalizing checkpoint. The ordinary binary handles all recovery commands.

The December 17 test passed for source and local binary packages.
In the first variant, the kill happened just after the payload sync. Alpha had committed, Bravo had files and a VDB entry under an
active journal, and Charlie was pending. Before the fix, the preview
proposed reinstalling Bravo. Both preview and execution now refuse the
active journal without replacing the checkpoint. The test previews
rollback, rolls back Bravo, rejects mismatched roots, job counts and
Python repair ownership, then installs Bravo and Charlie. It checks all
three world selections, ELF files and CONTENTS entries. It also tests the
24-hour cleanup rule by aging only fixture directories. The interrupted
source log and its marker remain available for inspection.

We repeated the crash, rollback and resume on two disposable roots in
a Firecracker guest with read-only Gentoo tools. Boot one killed the
coordinator in each root and rebooted. Boot two checked refusal, rollback
and resume. A third boot checked world, CONTENTS, payloads and
`arise doctor vdb` on the same disk. Each guest shutdown flushed the
disk. Sudden power loss remains untested.

In the second variant, SIGKILL arrived after the finalizing checkpoint,
immediately before the journal commit. We repeated both package modes
on a fresh disk. Rollback removed Bravo, but the checkpoint still marked
its finalization as uncertain. The CLI refused automatic replay and cleanup
and preserved the checkpoint byte for byte. The third boot confirmed both
roots still had only Alpha installed and no pending world selections had
been written. [Guest console excerpts](../evidence/PRECOMMIT_2026-12-17.txt)
