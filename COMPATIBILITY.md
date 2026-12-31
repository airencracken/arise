# Compatibility and recovery

Pick the question you need answered. Each row has its own tests. A pass in
one row says nothing about the others.

The PMS phase-ordering results cover `--strictness=pms`. Since 0.1.7,
Arise defaults to `portage`. See [when the two modes differ](docs/compatibility/PMS.md#which-mode-these-results-cover)
before comparing plans.

| Question | Evidence in this tree | Open work |
| --- | --- | --- |
| **PMS conformance** — Will an ebuild behave as specified? | `make test-pms` checks profile rules, shell settings, implicit USE flags, and phase behavior separately for EAPIs 7, 8, and 9, plus shared slot and database tests. | Verify the release candidate against the [completed chapter review](docs/compatibility/PMS_REVIEW.md#review-prose-by-chapter) and [recorded tests](docs/compatibility/PMS_RESULTS.md). |
| **Portage interoperability** — Can both managers use the same system? | `make test-interop` exercises both directions for GPKG, XPAK, and the Packages index, and installs a Portage package with Arise. [Portage behavior](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md) lists support by command and file. | Alternate managers through upgrades and removals. Check VDB fields, world, protected configuration, preserved libraries, and signatures after each change. |
| **Arise guarantees** — Can I trust a reviewed repair after an interruption? | `make test-recovery` checks plan drift, journal faults, pinned replacements, repeatable recovery, local edits, and missing runtime files. | Interrupt parallel builds at different commit points. Verify reboot, resume, rollback, and service data on each affected filesystem. |

For static binaries, also run `make test-rescue-launch` and the separate
`make test-rescue-userpriv` guest check. See the [standalone rescue
fixture](docs/testing/RESCUE_LAB.md#standalone-rescue-binary) for prerequisites.

Run the checks separately from a source checkout with Go and Python 3.
The interoperability fixtures also use Python 3.14 with Portage and GnuPG. Each target
fails on a missing or skipped required case. The [case list](scripts/check_compatibility.py)
defines the scope. The [table index](docs/compatibility/pms-assertions.tsv)
identifies the exact test for each of 650 selected values. The
[review](docs/compatibility/PMS_REVIEW.md) explains how to verify the
results and which entries describe permissions or retired features.

The Portage comparison tests 2,052 combinations of
USE requirements, defaults, and parent settings plus 864 `REQUIRED_USE`
cases across EAPIs 7, 8, and 9. The [repository comparison](docs/compatibility/PMS.md#check-dependency-choices)
checks real ebuild expressions separately.

Run `make compare-profiles` for a [three-way comparison with Portage and
pkgcore](docs/compatibility/PMS.md#compare-profile-decisions). It shows
where keyword acceptance or USE choices changed the result for a package.
Use `make compare-required-use` to give all three managers identical
flags. The [Gentoo sample](docs/compatibility/PMS.md#compare-use-constraints)
covers 43,016 selections across EAPIs 7, 8, and 9.
Run `make compare-pipestatus` to check [EAPI 9 pipeline failures](docs/compatibility/PMS.md#check-pipeline-failures)
in Arise, Portage, and pkgcore.
Run `make compare-phase-order` to compare [provider ordering](docs/compatibility/PMS.md#when-a-provider-must-be-ready)
in Arise, emerge, and pmerge using a temporary root.

The static Arise binary can diagnose a system without
Python. See the [recovery guide](docs/rescue.md).

Browse [where Arise, Portage, and pkgcore disagree](docs/compatibility/DIFFERENCES.md)
on identical USE and version inputs.

## Check the shared lock

Run `make test-interop` with Python 3.14, Portage, and a mounted `/proc`.
The [handoff test](internal/oplock/portage_handoff_test.go) uses a temporary
database. It forces the shared lock file to disappear while Arise is
waiting, then asks Portage to acquire the lock again. Portage must report
that the lock is busy until Arise releases it.

This check covers the mutation lock. Separate Arise builds coordinate
through an additional phase lock. Avoid running a second package manager
during a build. It can change the installed dependencies before the merge.

## Gentoo Prefix

Set `EPREFIX` to the installation path **inside** the target root.
For a system mounted at `/mnt` with Gentoo in `/mnt/opt/gentoo`, use
`ROOT=/mnt` and `EPREFIX=/opt/gentoo`. Omit `ROOT` on the running system.

```bash
ROOT=/mnt EPREFIX=/opt/gentoo arise info --value EROOT VDB_PATH
ROOT=/mnt EPREFIX=/opt/gentoo arise installed --check sys-apps/portage
ROOT=/mnt EPREFIX=/opt/gentoo arise doctor vdb
ROOT=/mnt EPREFIX=/opt/gentoo arise doctor rescue
ROOT=/mnt EPREFIX=/opt/gentoo arise sets @module-rebuild
```

Keep both variables set for follow-up checks. The read-only rescue report checks
the Prefix’s installed runtimes, ELF records, and Portage queue. A missing or
redirected database can hide dependencies. Check the mount, especially a
separate `/var`, before making repairs. Mounted Prefix [repairs](docs/rescue.md) cover missing launchers
and essential tools from a trusted backup at the same offset. Use `doctor portage`, `doctor linkage`, or `doctor llvm` for
focused checks.

Expect `/mnt/opt/gentoo/var/db/pkg` for the database. Configuration
defaults to `/mnt/opt/gentoo/etc/portage`. Explicit paths such as
`PORTAGE_CONFIGROOT`, `PORTDIR`, `PKGDIR`, and `--vdb-dir` still apply.
Check them before building. Use only trusted repositories and configuration.

```bash
EPREFIX=/opt/gentoo arise index
EPREFIX=/opt/gentoo arise --pretend app-editors/vim
EPREFIX=/opt/gentoo arise --buildpkgonly app-editors/vim
```

If you use a separate SDK, set `SYSROOT` to its absolute path.
For example, preview a build against an SDK at `/opt/sdk`.

```bash
ROOT=/mnt EPREFIX=/opt/gentoo SYSROOT=/opt/sdk arise --pretend app-editors/vim
```

Arise checks build tools on the running host (`BROOT`). In this example
it checks libraries in `/opt/sdk/opt/gentoo` for EAPI 7 and `/opt/sdk`
for EAPIs 8 and 9. If the plan needs a change in the host or SDK, make
it there separately, then preview again. Changes to either database
invalidate the reviewed plan. Avoid running emerge in any of these
roots during the build.

On the running system, `EPREFIX=/opt/gentoo arise config cat/pkg` runs
the installed package’s `pkg_config` hook. Only use this with trusted
packages. Arise requires the Prefix’s own configuration, VDB, and matching
installed `EPREFIX`. It refuses this command on a mounted Prefix.

### Install a local binary on a mounted Prefix

Use a trusted local archive built for the **same** `EPREFIX`. The example
expects the target’s repository index and local packages under
`/mnt/opt/gentoo`. Preview first. If a compatible binary is missing,
`-K` stops without falling back to a source build.

```bash
ROOT=/mnt EPREFIX=/opt/gentoo arise -pK app-misc/hello
ROOT=/mnt EPREFIX=/opt/gentoo arise -K app-misc/hello
ROOT=/mnt EPREFIX=/opt/gentoo arise installed --check app-misc/hello
```

Keep the target’s own VDB, configuration, and world file. Arise checks
the package offset, staged files, and replacement records. It does not
relocate binaries. Packages with lifecycle hooks also require a signed
GPKG, a trusted keyring, and compatible Arise phase state.

Preview a standalone removal with
`ROOT=/mnt EPREFIX=/opt/gentoo arise --pretend uninstall app-misc/hello`.
Use a trusted target. Hooks run installed code with your privileges.
Arise checks the Prefix, file list, and saved environment before removal
and keeps a recovery set in the target’s binary package directory.

For live Prefix merges and removals, source installs and repairs,
use the Prefix installation’s Portage.

### Test a Prefix upgrade

On amd64, run the [handoff test](scripts/test_prefix_handoff.py) as a
regular user with Meson, Ninja, Python 3, and trusted unpacked Portage
sources. The test builds Portage in a temporary Prefix and uses the
host shell, Python, and compiler.

```bash
make static
python3 scripts/test_prefix_handoff.py ./arise /path/to/portage-3.0.82.2
```

Portage installs a source package. Arise checks it and builds upgrades
for EAPIs 7, 8, and 9. Portage installs each GPKG with `emerge -K1`.
The test checks the merge type, hook order, and version values during
each upgrade. After every install, Arise checks the installed phase names
and runs `pkg_config` with the version saved by `src_install`.
Arise also checks a copy mounted under a different `ROOT`. After the test
moves the copy’s database aside, `doctor rescue` must report the missing
database and withhold dependency checks even though the original is intact.
Portage then removes the final package. The test checks
that both the payload and VDB entry disappeared. Only the temporary
Prefix is modified.

Run the same command with `--protected-link` to test a local configuration
symlink. Portage 3.0.82.2 and 3.0.83 left it in place and wrote each update to the
next `._cfg` file. Portage records the digest at the intended filename, while
Arise records the pending filename on its own installs. For the Portage
fixture, `arise installed --check` reports the symlink as a type mismatch.
The test checks that exact finding and verifies the pending file against
the recorded digest. Inspect both paths before attempting a repair.

On standalone removal of the EAPI 9 fixture, Portage 3.0.82.2 and 3.0.83
left `REPLACED_BY_VERSION` unset in both removal hooks. The test recognizes
that exact result on 3.0.82.2 and fails the hook check on 3.0.83 after
verifying removal. [PMS 11.1.2](https://projects.gentoo.org/pms/9/pms.html#replacingversions-and-replacedbyversion)
requires a defined value. Arise's [removal tests](internal/rebuild/prefix_test.go)
require an empty string in both hooks on EAPIs 7, 8, and 9.

## Alternating source transactions

Arise took turns with Portage 3.0.82.2 and pkgcore 0.12.51 on fresh
amd64 roots. All 12 sequences completed on EAPIs 7, 8, and 9. Each checked
17 hooks, installed metadata, ownership, digests, symlinks, and a local
edit under `/etc`. Arise applied moves for pkgcore. All 15 `pconfig package`
calls returned 1 even though their expected hooks ran.

[Compare the results](docs/compatibility/DIFFERENCES.md#alternating-managers)
before switching tools. In particular, `arise unmerge` leaves a selected
package in world. Use `arise deselect category/package` if you want it to
stay out of future world updates.

## What recovered in a Gentoo guest

A development build after 0.0.67 ran in an offline amd64 guest with
Portage 3.0.82.2, Python 3.14.10 and the split-usr desktop profile.
These results cover that installation.

| Failure or change | Verified result |
| --- | --- |
| Both python-exec dispatchers missing | `python3` and `emerge` failed. [Launcher recovery](docs/rescue.md#start-when-emerge-cannot-run) restored both from a matching backup. The hashes, world file, and package ownership records matched. An emerge preview worked after reboot. |
| No backup used | [Bootstrap](docs/rescue.md#start-portage-without-a-backup) ran Portage first through the versioned interpreter and then, with that executable missing too, through a temporary driver built against the surviving Python library. Both imported Portage and SSL and ran `emerge --version`. |
| Switching managers | Arise installed the Ceph and LibreOffice accounts with the expected ownership. Portage and then Arise replaced `acct-group/ceph`. All 1,296 installed records validated. World and the dependency report were unchanged. |
| Local edits before and after a logrotate rebuild | After [rollback](docs/rescue.md#preview-a-rollback) and reboot, both edits remained live. The saved file was staged under `._cfg`. All other ownership entries matched, and the recovery set passed verification. |
| Interrupted world update | Arise planned 92 actions after dependency repairs. After a checkpoint, termination, and reboot, Arise resumed the remaining 91. All 1,290 installed records passed the VDB check. PostgreSQL and Redis retained their test data on the next boot. |

## Test a rescue

Use disposable copies of the same failing system for each tool. Save the
initial world file, package database, local configuration, queues, and a
service data sample outside the test root.

| Starting fault | What counts as success |
| --- | --- |
| Broken python-exec or emerge | Identify the broken link without executing the target. Restore a verified launcher. Check interpreter startup and an emerge preview after reboot. |
| Missing or damaged installed database | Identify the affected root, keep Portage's queue visible and withhold dependency repairs. A fabricated empty database is a failure. |
| Blocked world update | Produce a reviewable sequence. Apply it in the guest and verify installed dependencies, preserved favorites, and working services. |
| Interrupted parallel upgrade | Resume only the outstanding work. Verify the original recovery set, restore it, and check local edits and service data again. |

Report successful recoveries, manual steps, elapsed time, and unexpected
changes separately. Use the same package set, profile, architecture, policy,
repository revision, and tool versions for a comparison. An accurate refusal
is useful evidence of safety. Count a recovery only after verifying the
result. There is no head-to-head rescue ranking yet.

## Report a difference

Include the smallest reproducer, EAPI, profile, architecture, tool versions,
repository revision, and configuration and VDB digests. Keep sensitive files
local. Record expected and observed behavior separately. Add the reproducer
to the affected test track.

Indexing should preserve unknown EAPIs and metadata. Execution must reject
unsupported EAPIs before fetching, building, or changing the target. Compare
the oldest supported Portage reference and current stable Portage when
updating fixtures.
