# Recover a Gentoo installation

| What failed? | Start here |
| --- | --- |
| Python or emerge | [Check the runtime](#start-when-emerge-cannot-run) |
| The shell on a mounted system | [Check files against a detached stage3](#restore-missing-build-tools-from-a-detached-stage3) |
| An interrupted upgrade | [Check queues and journals](#find-the-first-failing-layer) |
| An upgrade needs a version that left the tree | [Search local Git history](stuck-updates.md#find-a-missing-intermediate-version) |
| Installed metadata | [Review dependency repairs](#repair-installed-dependencies) |
| A completed update | [Preview a rollback](#preview-a-rollback) |
| Local configuration | [Recover a previous file](#recover-a-previous-file) |

These instructions use Arise 0.1.15 unless stated otherwise.
Back up the
installed database, configuration, resume files, and journals before repair.
**On 0.0.64 a recovery preview can apply changes.**

If emerge starts but cannot resolve a world update, follow the
[stuck update walkthrough](stuck-updates.md) to trace the blocker.

## Check a new installation before rebooting

From live media on the intended machine, mount the target and its boot
filesystems first. Check what is missing before changing the target.

```sh
awaken resume --target /mnt/gentoo
ROOT=/mnt/gentoo arise doctor network
maize compare --running --target /mnt/gentoo
awaken doctor --target /mnt/gentoo
```

[Awaken](https://github.com/airencracken/awaken) checks the installation
and [Maize](https://github.com/airencracken/maize) compares the target
kernel with devices in use. They are optional. Arise can check static
network configuration on its own. After boot, run `arise doctor session`
from the affected login to inspect the actual desktop session.

## Get Arise without emerge

On amd64, you can run Arise directly from a trusted live environment.
Download the [static 0.1.15 archive for Linux amd64](https://github.com/airencracken/arise/releases/download/v0.1.15/arise-bin-0.1.15-linux-amd64.tar.xz)
from the [GitHub release](https://github.com/airencracken/arise/releases/tag/v0.1.15)
on a working machine. Transfer it to a fresh directory on the rescue
system. In that directory, verify the archive before extracting it.

```sh
printf '%s  %s\n' bb8fbd9cde69a37cb622b8499275cabe00544f3650f1d0538dfa97e2ce106bff arise-bin-0.1.15-linux-amd64.tar.xz | sha256sum -c - &&
tar -xJf arise-bin-0.1.15-linux-amd64.tar.xz arise-bin-0.1.15-linux-amd64/arise &&
./arise-bin-0.1.15-linux-amd64/arise --version
```

Stop if verification or extraction fails. After a successful check, use
`./arise-bin-0.1.15-linux-amd64/arise` in place of `arise` in the
[read-only checks](#start-when-emerge-cannot-run). On a live USB, mount
the target filesystems first and set both roots to the mount point.
No overlay, Python installation, or working chroot is needed for those checks.

## Guided repair

**Arise 0.1.0 and later** support one command on a running
system or inside a prepared chroot. For scripted repairs, use the [separate preview and approval](#apply-a-reviewed-repair).

```sh
arise rescue
```

Run this in a terminal as root. Stop other package managers first and
back up important files and application data. Arise starts with installed
records, Python, Portage, LLVM, ELF, and dependency checks. You can see
these findings even if the profile or repository index is missing.

- **No findings** means no repair was indicated by these checks. If
  emerge still cannot update world, [trace the update conflict](stuck-updates.md).
- **Only manual checks remain** means Arise has no automatic package
  repair to propose. It exits with status 1 before asking to build an
  index. Run `arise --verbose doctor rescue` and follow each suggested
  check. A verified package repair can still leave these findings.
- **Missing index** prompts you to build one from the configured local
  repositories. Only agree if you trust them. This can evaluate ebuilds.
  Existing indexes are reused. Run `arise index` after external syncs.
- **Proposed repair** lists the packages in each stage. It can include
  removals. Check for local consumers and ensure there is room for
  backups. Press Enter to decline. Accepting the index prompt alone
  never authorizes a package change.
- **After confirmation** Arise rechecks the reviewed state, captures a
  recovery set, applies the verified source plan, and checks the result.
  Keep the first set path. Earlier changes can remain if a stage fails.
  Check `arise recover status` before [reviewing rollback](#preview-a-rollback).

An active transaction, incomplete installed records, or an unverified
repair stops the process. Alternate roots, installed databases, and
configuration roots get diagnosis only. Arise does not change policy
or perform a world upgrade. It cannot prove that every service starts.
Check any remaining findings and test the affected programs.

Use `arise --pretend rescue` for a preview with an existing index.
Piped answers cannot approve a repair. For automation, use the
[explicit approval workflow](#apply-a-reviewed-repair).

## Test the repaired program

**Arise 0.1.9** distinguishes static checks from functional tests.
A clean database can coexist with a broken compiler. Guided rescue prints
suggested tests for supported packages after a repair. Running them is
a separate decision.

Use an unprivileged account on a **trusted local system**. These tests run
installed code with your permissions. Use `arise doctor rescue` for a mounted
root or an installation you cannot trust. Preview the program path first.
Choose one test and substitute the installed version.

```sh
arise --pretend rescue verify clang:19
arise rescue verify clang:19
arise --json rescue verify perl
arise rescue verify python-cffi:3.14
arise rescue verify rust-bin:1.98.1
```

Clang and Rust must compile, link, and run a native program in a private
temporary directory. If execution fails with permission denied, check
whether `TMPDIR` permits execution. The Perl test parses an option with
`Getopt::Long`. The Python test imports CFFI and allocates a native integer.
Each test has a 45-second limit and leaves package records alone.

A preview and a successful test both exit 0. Only a successful test sets
`verified` to true in JSON. A failed check exits 1. Inspect `stage` and
`problem` before retrying. An invalid selector exits 2. Passing one test
says nothing about old consumers that still need a different ABI. Repeat
the original failing workload and [check the repaired system](#check-the-repaired-system).

## Start when emerge cannot run

**Arise 0.0.66 and later** include read-only recovery checks. Copy the
static Arise binary to a trusted rescue environment. The target can be a
Portage-only system with no working Python, repository, profile, or Arise
index. For a mounted system with the standard layout, run

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise --json doctor portage
```

On a running system omit the two environment assignments.

For a mounted Gentoo Prefix, set the path inside the target separately.
These examples use a Prefix installed at `/mnt/gentoo/opt/gentoo`.
These commands require Arise 0.1.12 or newer.

```sh
ROOT=/mnt/gentoo EPREFIX=/opt/gentoo arise info --value EROOT VDB_PATH
ROOT=/mnt/gentoo EPREFIX=/opt/gentoo arise doctor rescue
ROOT=/mnt/gentoo EPREFIX=/opt/gentoo arise --json doctor portage
```

Check that the database is under the intended Prefix. If a mount or database
is missing, preserve any pending Portage work and mount the missing filesystems
before retrying. An unavailable dependency check cannot establish a clean
system. Keep the same environment for every follow-up command. For missing Python and
Portage launchers or essential build tools, preview a repair using a trusted
matching backup. In this example the backup contains the same Prefix at
`/backup/opt/gentoo`. The preview works with a read-only target.

```sh
export ROOT=/mnt/gentoo EPREFIX=/opt/gentoo
arise rescue plan --from-root /backup
arise --json rescue plan --from-root /backup
```

On a mounted Prefix, `doctor rescue` checks the supported build tools as
well as Python and Portage launchers. Use `arise --verbose doctor rescue`
to list every missing or damaged path. A program already present with the
wrong checksum needs manual review.

Use `rescue plan --tui --from-root /backup` or `doctor rescue --tui` for
read-only terminal review. Check the target, backup, proposed paths, and
checksums. To restore only missing links to recorded programs, omit
`--from-root`. A missing program needs matching backup bytes. Arise will
refuse to overwrite existing files. After verifying the backup and making
the target writable, replace DIGEST with the reviewed plan SHA-256.

```sh
arise --approve-plan-sha256 DIGEST rescue apply --from-root /backup
arise doctor rescue
```

Apply locks the installed database and rebuilds the plan. Starting with
0.1.12, a Prefix, launcher, or tool repair approval includes the filesystem
and directory identities of the target root and destination directories.
You can remount the same filesystem writable. After switching disks,
mounting a separate `/usr`, or replacing a destination directory, check the
mounts and preview again. Keep the target idle during the repair.

An ordinary
publication failure triggers an attempt to undo files created by this run.
A power loss may leave a partial repair. Inspect the target and preview
again before retrying. This command does not run target programs, reinstall
packages, or repair dependencies. Use the package manager inside a working
Prefix for those tasks.

### Other installed-system checks

- `arise doctor health` includes the checks below in one installed-package
  scan. It also checks operation journal headers, saved Arise progress,
  build space, and pending `._cfg` files under `/etc`. Start with the
  first suggested check. A running job can have both a journal and a
  checkpoint. Let it finish before attempting recovery. Use `--verbose`
  for every finding. Exit 0 means these checks found nothing, and exit 1
  means a finding or a failed inspection. For Gentoo Prefix, use
  `doctor rescue` and the focused checks it suggests.
- `arise --verbose history transactions --limit 1` shows the last recorded
  Arise run and which package completions it recorded. An `open` run has
  no recorded finish. The process may still be running, or the log may
  be incomplete. Check `arise recover status` and `arise maintain resume
  --check` before deciding what to do. For earlier package timings,
  including emerge runs, use `arise history --since 7d`.
- `doctor rescue` reads the installed records once. It checks VDB integrity,
  recorded Portage launchers, Python executables, selected standard library
  files, and native extension headers, and LLVM targets. It withholds the
  dependency check if installed metadata is incomplete. The text shows counts, one
  example per area, and a follow-up command. Use `arise --verbose doctor rescue`
  for all findings or `--json` for structured output. A clean static check cannot prove imports work.
- `doctor portage` reads the active and backup queues from the target's
  `/var/cache/edb/mtimedb` even when the VDB is unreadable. Compare the CPVs
  and destinations with installed versions. Saved actions can be stale.
  Preserve the file. Arise never runs the queue or unpickles legacy data.
  Exit 1 means an active queue or an inspection error. A backup alone
  returns 0. An absent file means no queue was found at this location.
- Restore the profile and trusted repositories before planning. In the
  intended repair environment run `arise index`, then preview Python repair
  as described below. For a damaged Portage package check
  `arise installed --check sys-apps/portage` and review
  `arise --pretend sys-apps/portage`. After repairs verify imports and
  repeat the original emerge command in pretend mode.

For an interrupted **Arise** install, inspect `arise recover status` first.
If an operation is active, [check its journal](#resolve-an-interrupted-package)
before using `arise --resume --pretend` to review the remaining actions.
The command restores a saved confirmation prompt. Skipping an action
with `--skipfirst` drops its corresponding pending world selection. Check
the dependency plan again before applying a skip. Mutating resumes refuse
`--nodeps` and `--onlydeps`. Keep Python repair checkpoints together and
use the cleaner's own resume command.

If the original world update held back a library, its consumers may
still be queued for rebuilds. Arise keeps an installed
library that already satisfies a `:=` dependency on resume. A newer
subslot in the repository alone does not require an upgrade. A saved
library replacement or a newly required version still goes through the
normal dependency and removal checks.

Arise preserves an existing checkpoint when starting an
unrelated install. If Arise prints a separate progress path, record it.
After an interruption use `arise --resume-file PATH --resume --pretend`
to inspect that job. A successful install retires its own checkpoint
after updating world. A failed world update leaves it available for
retry. On an older system a completed job can still have pending world
selections. Inspect the file and its selections before finalizing it.

If an older Arise stopped at a `.keep_` file, leave the files in place.
Earlier versions used an underscore before the slot where Portage uses a
hyphen. Arise can reuse an empty marker when the package
still owns its unchanged older counterpart and the incoming file matches.
Check any remaining collision with `arise installed --owner PATH` before
making changes. A preview checks the queue. File checks happen after staging.

Warnings about processes running older executables can follow a partial
upgrade. Each line identifies an executable and its affected processes.
Use `--verbose` during a transaction to include every PID. Restart services
and relaunch applications when safe.

## Restore missing build tools from a detached stage3

If the mounted system cannot start a shell, run Arise
from the live environment. Mount the damaged installation at `/mnt/gentoo`
including its own `/usr` and `/var`. Keep a verified, extracted stage3 or
matching backup separate at `/mnt/stage3`, preferably read-only. Back up
the target first and stop package operations on it.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo \
  arise rescue tools --from-root /mnt/stage3 sh make tar zstd
```

This preview checks the target's installed package records. Omit the names to
check all supported tools. Selecting `sh` also checks the Bash executable
when the recorded link points to Bash. The preview reports physical paths
on systems with `/bin -> usr/bin`. It runs no programs from either root.

Review every path and the donor's provenance. A matching package version
alone is insufficient. Each executable must match the target's recorded
checksum. A different stage3 build may fail this check. Use a matching
backup in that case. A missing supported link can be recreated without
a donor if its program is intact. Existing paths are never overwritten.

When the preview has no blockers, replace `DIGEST` with its SHA-256 value.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo \
  arise --approve-plan-sha256 DIGEST rescue tools --from-root /mnt/stage3 --fix sh make tar zstd
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise rescue tools sh make tar zstd
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue
```

Arise rechecks the plan under the installed database lock, stages the files,
and publishes programs before their links. An interruption can leave some
files restored. Preview again before retrying. The checks cover selected
files only. Missing libraries, a damaged loader, or broken installed records
need separate repair before the shell can be trusted to run.

## Restore missing Python and Portage launchers

If both `python3` and `emerge`
fail, start with the shared dispatchers. A missing `python-exec2` can
leave a perfectly good `emerge` link pointing nowhere. On older systems
a source rebuild can also require changing Python targets while installed
packages still depend on the old ones.

```sh
arise doctor rescue
arise rescue launchers
```

The second command previews a file repair without running Python or
opening a repository index. It checks the recorded Python 3 interpreters,
python-exec dispatchers, emerge scripts, and their entry links. Arise can
recreate recognized missing links from the VDB alone. For a missing
executable, mount a **trusted matching backup** and preview again.
Point at the backup root containing `usr/`, not its bin directory.

```sh
arise rescue launchers --from-root /mnt/backup
```

Check each package, path, link target, and executable SHA-256. Arise
compares the backup bytes with the MD5 in the installed CONTENTS.
That check cannot establish the origin or trustworthiness of a backup.
If any path is blocked, there is no approval digest. Existing files and
redirected links are never overwritten. Preserve them and investigate
the owner with `arise installed --check dev-lang/python-exec` or the
corresponding package.

To restore, substitute the reviewed digest and repeat the same options.
Omit `--from-root` for a link-only preview and restore. For a mounted
target, use the same absolute `ROOT` on every Arise invocation.

```sh
arise --approve-plan-sha256 DIGEST rescue launchers --fix --from-root /mnt/backup
arise doctor rescue
arise doctor deps
```

Arise checks for pending package operations and rebuilds the plan under
the VDB lock. It stages all files first, then publishes each missing
path without replacing an existing one. A crash can leave a subset
restored. Repeat the checks and review a fresh preview. The command
leaves the VDB, world, and Python preferences alone. It cannot reconstruct
lost modules or migrate retired consumers. For missing modules, review
`arise rescue plan` and local binary packages.

On the running system or inside a trusted target environment, check
`python3 -c 'import portage'` and `emerge --version`.

### Start Portage without a backup

If python-exec is broken or you lost the Python executable or emerge
script, check whether enough of the installation survives.

```sh
arise rescue bootstrap
```

The preview reads installed checksums and files without starting Python.
It looks for a CPython 3.8 or newer slot with matching Portage modules
and a standard library marker. It prefers an intact versioned interpreter.
If only the corresponding shared library survives, Arise can compile
a small temporary interpreter with `/usr/bin/cc`. Select a specific
minor with `--python 3.11` if needed.

Only proceed on a trusted system with a trusted installed database,
toolchain, and libraries. These checks cover selected files. They cannot
authenticate the installation or guarantee that every import works.
Run the following inside the target system or its prepared chroot.
A mounted target supports preview only.

```sh
arise rescue bootstrap --create
```

Arise rechecks the files, creates a private directory under `/var/tmp`,
and prints two commands to test Portage imports and `emerge --version`.
The directory must permit execution. Use those exact paths to avoid
the damaged dispatchers. Arise never runs the generated commands.
`--pretend` keeps creation in preview mode.

The temporary commands leave installed entry points unchanged. Build
phases may still use the broken paths, and even a Portage preview can
process repository moves. Preserve the VDB first. Repair the installed
packages, rerun `arise doctor rescue`, check the normal commands, and
delete the private directory when finished.

## Find the first failing layer

| Symptom | First check | What to do with the result |
|---|---|---|
| Interrupted install | `arise recover status` | Inspect the affected journal before starting another transaction. |
| VDB entry without CONTENTS | `arise doctor vdb` | Restore ownership evidence from a matching backup or package. An empty file loses ownership data. |
| Invalid installed dependency or literal shell variable | `arise doctor vdb` | Inspect the reported package and field. Restore the exact installed metadata from a trusted backup or rebuild. Never evaluate the damaged text. |
| Pre-existing validation issues | `arise doctor deps` | Inspect the exact requirements, candidates, and consumer versions. Add `--suggest` to look up rebuild targets. |
| Python missing or damaged | `arise python-cleaner --check` | Look for missing slots, unusable executables, and consumer rebuilds. |
| Executable present but Python fails to start | `arise python-cleaner --check --probe` | On a trusted system, check startup, standard library imports, version, and free-threaded ABI. |
| Source build unavailable | `arise --pretend --usepkgonly --binpkg-respect-use dev-lang/python:3.14` | Substitute the policy slot and review the selected local binary and dependencies. |

For a mounted system, set both roots for a static check. The examples assume
the standard directory layout.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor rescue
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor vdb
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise python-cleaner --check
```

If the database is missing, verify that the target's separate `/var` is
mounted and check `/mnt/gentoo/var/db/pkg`. Keep any saved Portage queue.
Do not initialize an empty database. If the records are gone, restore a
matching backup before planning package repairs.

A mounted root does not isolate execution. Use a trusted, appropriately
prepared environment such as a chroot for runtime checks and repairs.
Check repository, index, world, work, and resume paths before mutation.
See [configuration paths](configuration-layout.md).

## Trace installed dependency failures

`arise doctor deps` checks installed RDEPEND, PDEPEND, and REQUIRED_USE using
only the VDB. It skips historical build tools. Use it on a mounted root
with `ROOT=/mnt/gentoo` or point `--vdb-dir` at an isolated copy. An
incomplete inventory stops the check. Inspect `arise doctor vdb` first in
that case. A syntax check alone cannot detect a missing runtime provider.
For long reports, Arise shows examples of repeated failures involving the
same installed providers. Run `arise --verbose doctor deps` for every
requirement. Removal simulations always show newly introduced failures.

```sh
arise --json doctor deps
arise doctor deps --suggest
arise doctor deps --without virtual/example-1 virtual/other-2
```

Arise 0.1.9 groups version, slot/subslot binding, and USE failures
under **Installed providers outside recorded requirements**. Use
`arise --verbose doctor deps` to see the consumers or read
`provider_conflicts` in the JSON from `doctor deps` or `doctor rescue`.
For example, several Perl modules can require older Perl subslots even
when the current interpreter works. Check which modules need rebuilding
before considering a downgrade. A group counts each finding once. An
alternative may allow a different package, so review the original expression.

**Check installed provider metadata** groups
direct requirements by the installed package that could satisfy them.
It appears when the version, slot, and repository match and declaring
flags already enabled in the provider's USE would satisfy the entire
atom. The check uses IUSE_EFFECTIVE when recorded and IUSE otherwise.
An old record may lack implicit declarations. Check the original build
and a matching backup before deciding which record to trust.

Use `arise --verbose doctor deps` for every flag or inspect
`provider_flag_gaps` in the JSON from `doctor deps` or `doctor rescue`.
Groups can overlap. The individual findings remain authoritative.
A metadata repair can clear a dependency warning while the installed
program still fails. For LLVM and Clang, check `arise doctor llvm` even
after `arise doctor deps` stops reporting the toolchain.

The optional source lookup uses the configured repository index, masks,
and keyword policy. Review the suggested same-slot targets with
`arise --pretend --oneshot --complete-graph`. A visible ebuild may still
have unsatisfied dependencies. Check repository freshness, binary builds,
and policy before treating an unavailable version as obsolete.

Replace the example versions with exact installed CPVs. The simulation
compares the current and hypothetical inventories. New failures are marked
`NEW` in text and `introduced: true` in JSON. A finding or inspection error
returns 1. A clean result returns 0. Neither check authorizes removal.
Review world and system requirements and preview the exact removals with
`arise --pretend uninstall` for transaction and ELF checks. Dependency
metadata alone cannot tell whether a package is still wanted.

## Rehearse a change

These checks are read-only. Start with the installed database
even if Python, emerge, or the repository index is unavailable.

```sh
arise why --keep llvm-core/llvm:19
arise --verbose why --installed dev-lang/rust-bin
arise simulate --remove llvm-core/llvm:19
arise simulate --disable-use ssl
arise simulate --enable-use ssl net-misc/curl
```

`why` follows active dependencies from world and system selections. It
prefers an entirely runtime path and shows the shortest path from world
when it differs. It includes active USE conditions and recorded ELF users.
With `--keep`, each matching version gets its own removal simulation.
Arise checks visible same-slot recipes from the same repository against
the remaining installed providers. A recipe can suggest a rebuild or
upgrade. Preview it first, then recheck linkage and cleanup after the
change. A source declaration cannot predict the resulting ELF links.
An alternative is another currently satisfied choice. The path explains
current metadata, which cannot tell you who originally installed a package.
Missing selection history limits the result. A missing path never proves
that removal is safe.

`simulate` compares runtime and REQUIRED_USE findings before and after
the proposed change. It reports lost build or install requirements
separately. Removing a broken owner does not count as repairing it.
Removal previews also consult protected selections and recorded ELF
consumers. They require the profile and world files. A USE experiment
changes the effective flags of installed packages declaring the flag,
optionally limited to matching atoms. It cannot predict ebuild changes,
rebuilt files, profile overrides, or provider substitutions. Check the
results even when the command exits successfully.

### When a single package update would break its consumers

The original command can fail while Arise finds a verified alternative.
Look for a preview with `--update --complete-graph`. This includes affected
installed consumers. If the preview also lists package.use entries,
review them together. Run with `--verbose` or `--json` to see the full
proposal. The rules can affect future versions and may enable additional
features. Check the action list again with the proposed configuration
before installing. These diagnostics never approve the failed request.

Arise checks up to four rounds of changes and 128 package.use lines.
It only advertises the combined preview after the resolver and independent
plan audit agree. The audit can still warn about unrelated installed damage.
The proposal can be larger than necessary. Review outstanding
`dispatch-conf` entries, especially after package moves.

### Comparing world updates

Use a current index and profile. Choose `arise -puDN @world` to preview
the transaction Arise would run. Choose `arise --deep simulate @world` to
check the projected installed system for new problems. Here `--deep`
is a global switch, `simulate` is the command, and `@world` is the target.

```sh
arise simulate @world
arise solve @world
arise solve --keep llvm-core/llvm:19 --no-downgrades
arise solve --no-removals
arise solve --minimize-rebuilds --prefer-binary
arise solve sys-apps/portage dev-lang/python
```

`simulate @world` projects an update and reports new runtime issues,
independent audit failures, and changes to recorded build bindings.
Use global `--deep` for a deep update. A historical binding alone cannot
justify an action. Exit 1 means the complete preview could not be verified.

`arise --deep simulate @world` can also rehearse
a migration when the projected update breaks installed consumers.
It shows blocker removals separately from build order failures.
Arise can try one additional request for consumers with a matching slot
and check which old Python packages or empty virtuals lose their last
consumer **after** the update. If it finds a rename, review
`arise maintain moveinst --check` and repeat the simulation after resolving
the move. A zero runtime count cannot validate a build or a removal.
Never remove the listed packages in advance. Recheck dependencies and
linkage on the updated system before considering cleanup.

A **blocker rehearsal** follows the listed order. Arise checks what the
requester needs to build, then looks for new runtime dependency failures
after each removal and again after the requester merges. A failure can
matter even if it clears on merge. An interruption could leave the old
package gone and its replacement missing. Use `--verbose` for the affected
requirements.

If an installed virtual still needs the removed package, Arise can test
its planned upgrade immediately after the replacement. This local trial
checks prerequisites, build dependencies, and new runtime failures. It
assumes the earlier steps succeeded. It does not reorder the installation
or validate later builds, parallel jobs, services, or file ownership.

`solve` with no targets compares automatic repairs, including targeted
cleanup when necessary. Explicit package targets request installation
only. The search ranks options by policy edits, removals, version holds,
and then action counts. When an update breaks a runtime dependency
and changes a separate build binding, Arise can try an explicit build
consumer alongside a narrower set of holds. The summary lists every proposed removal and each stage's targets.
Use `arise --verbose solve @world` to see individual actions. Review the
stages in order and replan after each one.

- `--keep ATOM` protects matching installed versions and repositories.
  Repeat it for multiple selections. A same-version rebuild is allowed.
- `--no-removals` excludes cleanup. `--no-downgrades` checks versions
  within installed slots.
- `--minimize-rebuilds` tries dropping up to twelve explicit automatic
  repair targets while preserving payload repairs and validating each
  candidate. It cannot establish a global minimum.
- `--prefer-binary` compares local builds for repair targets. A mixed
  preview checks packages selected by the source plan. A source-free
  fallback can scan the full cache. Use the global binary signature
  options to require trusted archives. Both preferences favor fewer source
  builds after policy and removal costs. Neither applies to `@world`.

`solve @world` first checks the direct update. If installed dependencies
are already broken it can preview targeted cleanup and a repair stage.
This search handles dependency damage. Use `doctor rescue` for damaged files.
It can request affected consumers, hold providers, or restrict packages
already installed to their existing slots. It tries relaxing up to six
version holds and rechecks the resulting plan each time. Review deferred
updates separately. Ordinary installs do not inherit the constraints.

All searches are bounded. Exit 1 can mean no verified solution was found.
Dependency validation does not guarantee a successful build or working
payload. These reports cannot authorize `rescue apply`.

## Check shared libraries

If a program reports a missing shared library, start with `arise doctor linkage`.
You can also check a mounted system without starting any of its programs.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor linkage
```

- **Unreadable file.** Check permissions on the file and its parent directories.
  The scan needs read access to tell whether the file is usable.
- **No usable provider found.** Note the program, library name, and ABI.
  Check any unreadable files first. Use `arise --pretend revdep-rebuild` to
  list potential rebuilds. This separate check relies on installed package
  records and can miss a damaged library that still exists on disk.

After a repair, rerun `arise --verbose doctor linkage` with the same root.
Confirm that Arise can read the file and that the original library finding
is gone. On a trusted, running system, try the affected program again.

`doctor linkage` inspects recorded `NEEDED.ELF.2` objects and providers
inside the target. It checks ELF headers and executable permissions, matches
recorded ABI and SONAME, and looks in common library directories for
unrecorded providers. It never runs the loader or a target executable.
Machine and class checks cover x86 and x86-64. This is a diagnostic scan.
Private search paths, unrecorded objects, stale records, and unreadable files
can affect the result. Recheck reported files against package ownership.
`doctor rescue` also checks recorded GCC, Perl, and glibc entry points.

## Plan a repair without changing the target

Keep `ROOT` and `PORTAGE_CONFIGROOT` set for a mounted system. For source
plans also point `--db` at an index built for the target repositories.

```sh
arise --json doctor linkage
arise rescue plan sys-apps/portage dev-lang/python
arise --json rescue plan @world
```

With no atom, `rescue plan` looks for installed packages with broken
dependencies or damaged runtime files. Supply explicit atoms when the
provider is unknown. Fix invalid VDB records first. For source plans Arise
tries the current policy, intermediate upgrades, and then possible USE,
keyword, or unmask changes. It never edits policy. Review every suggested
exception, especially a masked version.

A verified stage satisfies the modeled build prerequisites in order and
passes a separate final dependency check, including retained packages.
It cannot prove a build will succeed or restore missing files. Stages
contain install actions only. Replan after each change and repeat the
original diagnostic. An exhausted search returns status 1 without an
executable plan. Its limits can exclude valid solutions.

### Choose how far to search

Source rescue defaults to `auto`. It starts at normal effort and continues
at deep effort within the original deadline if no repair verifies.
Save a fixed level with `rescue.effort = deep` in `~/.config/arise/arise.conf`.
Use `--effort auto` to restore escalation for one command.

```sh
arise rescue --effort quick
arise rescue plan --effort normal
arise --json rescue plan --effort deep @world
arise --resolver-timeout=15m rescue plan --effort exhaustive dev-lang/python
```

The first command is interactive and can apply a repair after confirmation.
The other three only plan. Put `--effort` after the command. The level
applies to guided rescue, source plans, and `rescue apply`. Binary plans,
cache, and work commands do not take it.

| Effort | Attempts | Install stages | Independent policy entries | Coordinated USE entries |
| --- | ---: | ---: | ---: | ---: |
| quick | 5 | 1 | 1 | 0 |
| normal | 40 | 2 | 3 | 0 |
| deep | 120 | 3 | 5 | 128 |
| exhaustive | 400 | 5 | 8 | 256 |

These are ceilings. A search can finish much earlier. The first 40
attempts count toward the 120 on escalation. An attempt can validate an
entire graph. `--backtrack` controls the solver inside each attempt.
`--resolver-timeout` limits the planning search, with a default of five
minutes. Even exhaustive search can miss solutions.

An old installation can have different dependencies from today's
recipe for the same version. If a direct source repair fails, even
quick can spend an attempt checking the dependencies recorded for
packages that stay installed. Every rebuild still uses the current
recipe. This retry keeps the full dependency and build-order checks.
It does not apply to `@world` updates or binary plans.

When the selected strategy is **Retain installed dependencies**, use
the stage targets with `arise --pretend --deep --complete-graph --dynamic-deps=false --oneshot install`
to reproduce the preview. If the plan needs new slots, review those
separately and replan. Arise needs an installed package to back up for
each action before it can apply the repair.

Deep and exhaustive compare up to three verified choices in the report.
Arise prefers a plan under existing policy. Within a search it ranks fewer
same-slot downgrades, fewer edits, fewer package actions, and fewer stages,
in that order. The cleanup scope stays fixed. Automatic planning can drop
a rebuild only if the remaining actions pass the full repair check. It
keeps explicit requests and packages with damaged files. Review the
alternatives separately. They are not extra steps in the recommendation.

Terminal progress shows elapsed time, attempts, and improvements. Use
`--verbose` for progress when redirecting output and for the full lists.
During planning, Ctrl+C or the deadline can leave a verified candidate
for review. A stopped search exits 1 and cannot authorize execution.
Repeat the search before applying. Use the same effort for preview and
approval. A plan requiring policy edits cannot be applied directly.

`arise solve --effort deep @world` spends more attempts checking whether
version holds can be lifted. On repair targets, solve uses the source
search budgets above. On install, effort changes conflict advice only.
For example, `arise --pretend install --effort quick sys-cluster/ceph`
limits the alternatives checked after a failure. Solve and install default
to normal.

### Repair one package while another remains broken

By default, `rescue plan` and `rescue apply` require a clean dependency
check after each rebuild stage. If a broken, unrelated package prevents
a Python rebuild, name the installed Python slot and compare both plans.

```sh
arise rescue plan dev-lang/python:3.13
arise rescue plan --recovery-policy=targeted dev-lang/python:3.13
arise --pretend --save-plan python-repair rescue apply --recovery-policy=targeted dev-lang/python:3.13
```

Check every `Deferred` line before approving. With `--json` the plan
records `recovery_policy` and each affected stage lists `deferred_findings`.
Only pre-existing, unchanged missing dependencies, unsatisfied alternatives,
and REQUIRED_USE failures outside the repair can remain. A broken build
or runtime prerequisite, blocker, incomplete VDB, or new failure still
stops the repair. The usual approval, backup, and rollback rules apply.

```sh
arise --approve-plan python-repair rescue apply --recovery-policy=targeted dev-lang/python:3.13
arise doctor deps
```

Repeat the policy and targets when approving. Arise compares the exact
remaining findings after each stage. A successful targeted repair can
leave work for `doctor deps`. Use `--recovery-policy=strict` or omit
the option for the whole-system check. The switch requires explicit source
atoms and only applies to this invocation. It cannot change ordinary
installs, automatic rescue, binary recovery, or profile interpretation.

### Preview targeted cleanup

Before uninstalling an application, use its exact entry from the world file
to see which dependencies would become unused. This works even when
`@world` cannot resolve. All three commands are read-only.

```sh
arise --pretend depclean --after-deselect games-engines/minetest
arise --pretend depclean llvm-core/llvm:19 llvm-core/clang:19
arise --json --pretend depclean
```

- **After deselection** limits candidates to the named world entries and
  their installed dependencies, including recorded library providers.
  Unrelated orphans stay installed and still protect their dependencies.
  Give multiple entries together to check shared dependencies. The world
  file stays unchanged.
- **Targeted cleanup** considers only the named packages. Specify a slot,
  version such as `=category/name-1.2`, repository, or unambiguous installed
  name. Unmatched or ambiguous targets stop the preview.
- **System-wide cleanup** includes older orphans. Review it separately.
  A shorter list after deselection is expected.

To see why a shared dependency stays, export the preview in either format.

```sh
arise --pretend depclean --graph dot --after-deselect games-engines/minetest > cleanup.dot
arise --pretend depclean --graph mermaid llvm-core/llvm:19 > cleanup.mmd
```

Arise writes plain text. If Graphviz is installed, render the first file
with `dot -Tsvg cleanup.dot -o cleanup.svg`. Open the second in a Mermaid
viewer. Arrows point from consumers to providers. Labels identify installed
dependencies, matching cached recipes, and ELF links. **Selected** marks
the world entry proposed for removal, **remove** its unused dependencies,
**keep** protected candidates, and **retained** other installed neighbors.
System-wide graphs focus on proposed removals and their direct neighbors.
Use a separate preview for JSON, cost estimates, or a saved approval plan.

Arise uses installed dependency bindings, enabled USE branches, world and
system selections, and recorded shared-library users. System-wide and
after-deselection checks conservatively protect all matching providers of
active alternatives for retained packages. A matching cached recipe can
protect a dependency missing from installed metadata. It cannot expand
the removal list. No resolver index, working Python, or ebuild execution
is required. Missing world data, unsupported world sets, or invalid records
can stop a preview.

Use `--verbose` for retention reasons. Existing broken dependencies may
remain, but a new installed dependency finding stops the preview. Check
local scripts, services, and private binaries separately. Dependency
records cannot describe all local uses.

To retire one application, save and inspect the plan before approving it.
`remove --with-deps` uses the same scope as `depclean --after-deselect`.
Keep the plan outside the installed database and Portage configuration.

```sh
arise --pretend --save-plan ./remove.json remove --with-deps games-engines/minetest
```

Check every removal and the exact world entry. If you want all of them,
repeat the same command with approval.

```sh
arise --approve-plan ./remove.json remove --with-deps games-engines/minetest
```

The same approval options work with targeted or system-wide `depclean`.
A bare `depclean` refuses to run. Arise checks the order, dependencies,
library consumers, and removal hooks under lock. It saves a recovery set
before the first removal and drops the named world entries only after
every removal succeeds. If the plan changes, preview it again.

**If cleanup stops**, run `arise recover status`. Resolve active journals
before undoing the cleanup. A journal rollback covers the interrupted
package. The recovery set covers the whole batch, including earlier commits.

Use the recovery path printed before removal. Check the saved versions and
world selections in the first command before running the second.

```sh
arise --pretend recover undo-cleanup PATH
arise recover undo-cleanup PATH
```

Undo restores the packages first, then adds missing selections without
overwriting later world edits. It refuses to replace a different version
in the same slot. For package-only recovery or an older set, review
`arise --pretend recover restore-set PATH` separately.

### Review installed costs and missing dependencies

`arise audit cleanup` ranks installed orphans and protected retired slots
by logical file size. A retired slot has a newer installed sibling and
no matching slot in the available index. Check its retention reason.
Use `--verbose` for all rows. Hard links count once across the report.
Skipped files, retained shared files, and recovery backups affect actual
free space. Compile times use Arise phase history. Remerge estimates use
completed merge history. An exact local binary candidate can still have
different build flags or files. Check `arise audit binary --binaries ATOM`.

`arise audit dependencies` checks active package names in each dependency
class against matching cached recipes, including inherited declarations.
It skips optional alternatives and reports coverage. A changed eclass
can explain a difference. Inspect the record and preview a rebuild before
changing anything. This audit never rewrites installed metadata.

After a successful world update, review the installed dependency count,
newly orphaned packages, replaced executables, preserved libraries, and
protected configuration reminders. The cleanup suggestion scopes the
preview to newly orphaned versions. To revisit it later, run
`arise --pretend depclean --since-last-update`. The date identifies the last
recorded, complete Arise update of `@world`. Resumes, partial updates, and
other package managers do not refresh it. Arise rechecks protections for
those exact versions. Missing history stops the command. An empty list
stays empty. Nothing is removed automatically.

With a current index, `arise rescue plan` can also identify retired packages
before it tries rebuilds. Automatic cleanup is limited to empty virtuals
with findings and older slots with a newer installed sibling. Related old
slots must be connected to a finding. A missing recipe alone is insufficient.
Explicit repair targets and binary plans never request cleanup.

Automatic rescue cleanup preserves
`sys-kernel/*-sources` packages. A missing standalone ELF object in a
kernel self-test directory is reported for manual review. Check the
tree with, for example, `arise installed --check sys-kernel/gentoo-sources`.
Confirm which trees you need for kernel and external module builds before
removing an old slot.

The optional JSON `cleanup` object describes a separate preview **before**
the install-only `stages`. Inspect `cleanup.targets` for exact versions and
`cleanup.dependency_findings_after` for the intermediate count. An unverified
repair withholds removal suggestions. `verified` applies to modeled dependencies.
Unreadable files and unresolved linkage checks still need inspection.
Use `arise --verbose rescue plan` to see the original findings and the
exact depclean preview. Keep a backup and rerun the planner after any
reviewed change. Do not feed the results directly to an uninstall command.

### Apply a reviewed repair

Use the same root, index, profile,
environment, and targets for preview and execution. Check for unfinished
transactions first. Keep a separate backup of important files. Arise can
recover packaged files and metadata, but local state changed by a package
hook may need separate recovery.

```sh
arise recover status
arise --pretend --save-plan repair-1 rescue apply
```

Read the exact removal list, rebuilds, and any unresolved checks. Verify
that local services, scripts, and private binaries can do without the old
slots. Explicit targets such as `rescue apply dev-lang/python:3.13`
limit planning to rebuilds and their prerequisites. The automatic form
may also remove retired packages. A saved name must be new.

Only after reviewing that preview, run the following commands.

```sh
arise --approve-plan repair-1 rescue apply
arise doctor rescue
```

Alternatively, supply `--approve-plan-sha256` with the preview digest.
A plain `rescue plan` cannot authorize execution. The approved plan must
use source packages, require no policy changes, and have an installed
predecessor in each affected slot. Stop other package managers and avoid
changing configuration until the run finishes. Arise checks active journals
and Portage's pending queue. It uses a private checkpoint for each rebuild
stage and leaves existing resume files alone.

Arise signs a recovery set covering the original packages before starting
the first stage. Save the **first** set path, which covers the whole repair.
Individual transactions can publish additional sets. Allow time and space
for those backups. Arise recalculates each stage against installed state,
checks the ordered actions, and runs the normal journaled transactions.
It checks the resulting installed records and dependencies after each stage
and runs the rescue checks again at the end. Unreadable files and unresolved
linkage still need separate investigation.

**If a stage fails**, earlier packages may already have committed. Check
`arise recover status` and resolve any active journal first. You can preview
a fresh plan for the remaining problems or review the original set for
rollback. Use the same root and directory options as for the repair.

```sh
arise --pretend recover restore-set "$SET_PATH"
```

To restore the reviewed set, run `arise recover restore-set "$SET_PATH"`
and then `arise doctor rescue`. Restoration runs in reverse capture order.
Files missing at capture remain missing. Restoring a damaged system can
bring its original findings back. Review configuration drift and protected
files, and follow the normal recovery verification procedure.
A recovery set covers packages replaced or removed by that operation.
New installations, including new slots, remain installed after restoration.
Compare them with the committed actions and run `arise doctor deps`.
Check which installed packages still need each addition before reviewing
a separate removal plan. Recheck installed dependencies
after restoring older versions.

### Work without a source repository

```sh
arise --binpkg-dir /mnt/cache rescue plan --binary sys-apps/portage
arise --json rescue cache "$BINHOST" sys-apps/portage
arise --binpkg-dir /mnt/cache --binpkg-trusted-keyring /keys/trusted.gpg \
  rescue cache --fetch "$BINHOST" sys-apps/portage
```

Set `BINHOST` to an HTTPS repository for the target profile. The local
preview reads archives. The remote preview reads only the Packages index.
Both model installed packages and the newest usable build per version and
repository using recorded USE and runtime and install dependencies.
Check architecture, ABI, profile, provenance, and freshness independently.
An index alone cannot authenticate an archive. Only `--fetch` downloads
archives, requires a trusted keyring, and verifies signatures. A later
failure can leave earlier verified downloads in the cache. No rescue
command installs these packages. Use `--pretend` to suppress downloads.

For a normal binary installation, require signatures and supply an absolute
path to a trusted keyring. Only trust signers whose code you would run as root.

```sh
arise --pretend --getbinpkgonly --binpkg-respect-use \
  --binpkg-require-signature --binpkg-trusted-keyring /etc/portage/trusted.gpg \
  sys-apps/portage
```

The preview uses your configured binhost. During installation, Arise verifies
the archive and checks the stored ebuild, package identity, and declared hooks.
It accepts matching Portage and current Arise environments. Removal hooks come
from each departing package’s installed record. If that record has an older
Arise phase ABI, review a source build. A failed `pkg_postinst` can leave the
package committed. Check the VDB and journal before retrying.

### Reclaim abandoned build space

```sh
arise rescue work
arise --pretend rescue work --clean
arise rescue work --clean
```

Select a different parent with `--work-dir`. Only the last command deletes
anything. Arise checks its own tracking record, exclusive lock, directory
identity, mount, and ages of the tracked tree. The parent must be owned by
the caller and protected from other writers. Active work, files less than
24 hours old, and untracked directories are left alone. This does not
repair journals or remove failed builds intentionally kept for debugging.

Use `arise clean failed-builds` to review failed builds separately. Add
`--apply` only after saving anything needed for debugging. Older failures
without tracking records are left alone. To discard future failed build
trees immediately, enable `fail-clean` in Portage's `FEATURES`.

### Reclaim committed journal space

```sh
arise doctor storage
arise clean journals --older-than 2w --keep 10
```

New package merges and removals use temporary copies for rollback.
Arise releases those copies and the duplicate capture log once commit
and finalization succeed. The path history remains available through
`arise --verbose recover status`. A failed finalizer keeps its evidence.
Recovery sets used by `recover restore-set` are stored separately.

For older operations, review the listed backup paths and counts before
repeating the exact command with `--apply`. Arise leaves the journal
metadata intact. Older commits do not identify failed finalizers.
To protect a specific operation, put a file named `.keep` in its
operation directory. Cleanup refuses active journals and pending queues.
Shared filesystem extents can reduce the space actually freed.

Both cleanup targets default to seven days, enforce at least 24 hours,
and stay separate from `clean all`. Use `--json` for structured previews.

## Repair installed dependencies

[Watch a world update recovery](https://airencracken.github.io/arise/#film-recovery).
On a copy of a workstation, emerge stopped on a broken LLVM dependency.
The recording shows how we inspected the damage, applied a reviewed repair,
and repeated the same preview.

Arise groups damaged fields by package. Older build markers
appear as a separate rebuild advisory. Run `arise --verbose doctor vdb`
to see individual paths, errors, and every candidate. For a repair preview,
add `--verbose` before `maintain` for reasons or `--json` for replacement
values. The preview and the applied plan use the same approval digest.

Run `arise recover status` and `arise doctor vdb` first. Preserve a separate
copy of the VDB and journals. Resolve interrupted operations before repair.
Prefer a trusted, healthy VDB backup of **the same installed build**.
Point the command at the directory containing the category directories.

```sh
arise maintain vdb --check --from-vdb /backup/var/db/pkg
arise --pretend --json --save-plan ./repair.json maintain vdb --fix --from-vdb /backup/var/db/pkg
arise --approve-plan ./repair.json maintain vdb --fix --from-vdb /backup/var/db/pkg
arise doctor vdb
arise --pretend --update --deep --newuse --complete-graph @world
```

Review the JSON replacements before the approval step. Use a fresh plan
filename. Append exact installed versions such as `llvm-core/llvm-19.1.7`
to each maintenance command to limit the selection. Check mode returns 1
for pending repairs or an error and 0 for a clean selection. The preview
leaves the VDB untouched. Applying rechecks the evidence under Portage's
lock, refuses active journals, and journals the batch. Missing or invalid
replacement data stops the entire selection.

An exact installed CPV with
`--from-vdb` also compares missing or empty fields with the same build.
Review these replacements carefully. Empty fields can be intentional.
The untargeted scan and repository mode leave empty fields alone.

By default, only malformed BDEPEND, DEPEND, IDEPEND, PDEPEND, RDEPEND, and
REQUIRED_USE files qualify. An unsatisfied, syntactically valid USE
constraint requires investigation and stays intact.
A backup must match build evidence including COUNTER, BUILD_TIME, USE, IUSE,
SLOT, and CONTENTS. This command cannot recover a missing ownership database.
Use real directories and regular files, without symlinks.

If no healthy backup exists, substitute `--from-repo /archive/gentoo` in
all three maintenance commands to reconstruct declarations. Use a trusted
snapshot with the same repository name, identical saved and repository
ebuilds and matching md5-cache fingerprint, EAPI, and SLOT. The ebuild
header, cache, and installed EAPI must agree exactly. If they differ, find
the matching snapshot or use a backup. The snapshot
must contain all recorded eclasses with matching checksums. If an overlay
needs a missing master eclass, use a matching VDB backup. Checksums cannot
authenticate the snapshot. Arise never sources ebuilds or expands
shell text here. A damaged field containing a built slot/subslot binding
requires a backup.

If you have independently established that installed IUSE declarations are
incomplete, you can request an additive reconstruction on exact versions.
This mode requires a matching trusted repository and an approved plan.
Review each proposed addition. The installed USE file, existing declarations,
and their defaults stay intact. Missing or conflicting declarations in
the source block the repair. The preview also includes malformed dependency
fields on the selected versions.

```sh
arise --pretend --json --save-plan ./flags.json maintain vdb --fix \
  --from-repo /archive/gentoo --restore-iuse category/package-1
arise --approve-plan ./flags.json maintain vdb --fix \
  --from-repo /archive/gentoo --restore-iuse category/package-1
arise doctor vdb
arise doctor deps
```

**Rebuild every reconstructed package** once the system can build again.
Eclasses may have changed and the cache cannot prove historical USE choices
or linked library versions. Review dependency and ABI checks even if
`doctor vdb` reports no remaining syntax errors.

## Repair Python in stages

1. Run `arise python-cleaner --check`. This reads Portage configuration, VDB
   records, and files without executing Python. Exit 0 means clean. Exit 1
   means findings or an inspection error. Exit 2 means invalid usage.
   With incomplete VDB records, resolve the reported issues first. The
   cleaner withholds the plan and orphan scan.
2. Run `arise python-cleaner --pretend` to resolve bootstrap and consumer
   groups. Add `--probe` to include installed interpreters that fail to start.
   Probes execute target code with a 30-second timeout each. Python runs
   with `-I -B`. Isolation flags do not sandbox imports.
3. Review the plan before `arise python-cleaner --fix`. Repeat `--probe` if
   the preview depended on it. Arise repairs interpreters first, regroups
   consumers after each transaction, and checks rebuilt native extensions.
   It creates or updates the python-exec preference only after validation.
4. After interruption use `arise python-cleaner --resume` with the same
   ROOT, VDB, target policy, and probe setting. Keep the executor checkpoint
   and its `.python-cleaner` companion together. Arise binds
   both to the same repair group. Preserve older checkpoints and use the
   original version to inspect them if Arise cannot establish ownership.
5. If a consumer has no ebuild, check for missing or stale repositories.
   Prefer restoring the repository or selecting a replacement. Only use
   `--resume --remove-unavailable` after reviewing the entire group.
   Arise requires each package to qualify as an orphan in a separate
   depclean check. The flag also works with `--fix`. Before considering
   removal, Arise checks that the installed package's repository and
   category are readable and looks for a restored ebuild.
6. Run the check again. Old interpreters and unowned files remain for
   manual review. A successful repair can still leave findings.
   `arise --verbose python-cleaner --check` shows up to 1,000 paths and
   reports the number omitted. Never treat that list as a deletion command.

For automation use `arise --json python-cleaner --check` and the
[version 2 schema](schemas/python-cleaner-report-v2.schema.json).
`complete` describes inventory integrity, `needs_work` describes findings,
and `probe_requested` records whether execution was requested. Both JSON
check and JSON pretend report the inventory and proposed stages only.
`resolution_checked` is false. Use text pretend for resolver validation.

## Select binary packages

| Goal | Command |
|---|---|
| Prefer compatible local packages with source fallback | `arise --pretend --usepkg --binpkg-respect-use ATOM` |
| Require a usable local package | `arise --pretend --usepkgonly --binpkg-respect-use ATOM` |
| Consider a configured binhost without downloading payloads | `arise --pretend --getbinpkgonly --binpkg-respect-use ATOM` |
| Export an installed package as a zstd GPKG | `arise quickpkg --gpkg ATOM` |

Replace ATOM with a package atom. The first three commands preview
the plan.
For a signed-only install, supply both `--binpkg-require-signature` and
`--binpkg-trusted-keyring=/absolute/path/to/keyring.gpg`. Verification uses
`gpgv`. Legacy XPAK cannot meet this policy.

A hosted install preview reads the current `Packages` index. A selected
file at the advertised path under `--binpkg-dir` counts as `0 KiB (verified
cache)` only after its size, advertised SHA512 and BLAKE2B digests, package
metadata, and requested signature checks pass. Arise checks again after
confirmation. It downloads missing or stale files and verifies replacements
before publishing them. If the file matches the index digests but fails
metadata or signature checks, acquisition stops. For an offline preview,
use `--usepkgonly`.

Arise compares RDEPEND, PDEPEND, and IDEPEND with the planned
source metadata. Whitespace differences are allowed. Different token order,
including a different provider preference, can cause source fallback or
a binary-only refusal. A matching older build may be selected. The plan
includes a digest of dependency and compatibility metadata that Arise
rechecks at preflight and install. This digest does not authenticate the
payload. Use signature verification with a trusted keyring.

Complete-graph repairs follow the same binary policy. If a provider changes
subslot, a matching version of the old consumer can still carry its old
build-time binding. Arise rebuilds that version from source and blocks
this implicit rebuild under `--usepkgonly`. Review the consumer in the
pretend plan before allowing a source build.

Arise writes zstd GPKGs. The default `quickpkg` output is a separate
machine-bound recovery artifact. Arise can create and restore both zstd
and bzip2 recovery archives with an empty `PATH`. It can also read and write
gzip, bzip2, and zstd package indexes without external compressors.
Ebuild phases may still need tools such as `tar` or `zstd`.

| Input compression | Reader |
|---|---|
| zstd, gzip, bzip2, uncompressed tar | Built into Arise |
| xz, lz4, lzip, lzop | Corresponding executable on PATH |

GPKG names its inner archives. A legacy XPAK file can have a `.tbz2`
suffix with another compressor. Arise checks the payload bytes and keeps
the XPAK trailer out of the decoder. A damaged stream must be reacquired.
Unsupported lifecycle hooks can still require a source build. See the
[compatibility matrix](compatibility/PORTAGE_COMPATIBILITY_MATRIX.md).

When a binary ships without an ebuild, phase state, or declared hooks,
Arise records `ARISE_BINARY_NO_HOOKS` in its installed package directory.
This lets you remove the package or reinstall it from source. Keep the
record with the rest of the VDB. If an older installation lacks its ebuild
and saved environment, restore matching metadata from a trusted backup.
Never add the marker by hand to bypass a missing recipe.

## Merge and restore protected configuration

Use `arise dispatch-conf /etc/example.conf`
to review one file. Omit the path to scan CONFIG_PROTECT. Existing automatic
rules in `/etc/dispatch-conf.conf` still apply. Use `arise --pretend dispatch-conf`
to list pending files without running the session.

For example, your file sets `port=8079` and disables an option with
`# log_level=debug`. The package ships `port=80`, `log_level=verbose`, and
a new `workers=4`. Pressing `a` stages just `workers=4` on your local copy.

| Key | What happens |
|---|---|
| `a` | Add all eligible new settings to a private draft. |
| `p` | Pick settings with `y` or `n`. Press `a` for all remaining settings or `q` to cancel the selection. |
| `v` | Edit the local or staged copy alongside a copy of the incoming file. |
| `m` | Run the configured manual merge command, normally sdiff. |
| `t` | Switch between incoming and merged versions. |
| `l` | Compare the incoming file with the merge. |
| `u` | Apply the version named in the prompt. Check which file is selected first. |
| `n` or `q` | Skip or quit. Private drafts are discarded and pending updates remain. |

The automatic three-way merge still uses the previous vendor file when
available. The `a` and `p` paths start with local contents, even if a
three-way merge is available. They recognize simple single-line
`key=value` files and INI sections. Names are compared case-insensitively
within each section. Existing values, commented-out keys, and keys in the
previous vendor file are skipped. Without a vendor baseline, a locally
deleted key can look new. Use `p` when in doubt. Order-sensitive files,
shell expressions, repeated keys, multiline settings, and other complex
formats need manual review. Always inspect the resulting diff.

### Choose a merge editor

Press `v` to run Vimdiff. In the left window, use `]c` to move to a
change and `do` to take it from the right. Save the left side and exit
with `:wqa`. Use `:cq` to cancel. Arise only stages the left copy.
Neither original is passed to the visual editor. The next prompt shows
the diff against the live file before installation.

Choose trusted foreground editors for `e` and `v` in `~/.config/arise/arise.conf`.

```ini
dispatch-conf.editor = vim -n
dispatch-conf.merge-tool = vimdiff -n -i NONE
```

For one session, use `arise dispatch-conf --editor vim --merge-tool 'vim -d'`.
These switches override `arise.conf`. With either key unset or set to
`default`, `e` uses `EDITOR` or nano, and `v` uses `ARISE_MERGE_EDITOR`,
then `arise-merge-editor` in `/etc/dispatch-conf.conf`, then Vimdiff.
Arise appends two paths in local, incoming order for `v` and waits for exit.
The existing `diff` setting controls printed comparisons and `merge`
controls the manual merge command. These are independent choices.

### Recover a previous file

Arise prints the archive path after an update. With the default archive
directory, the previous `/etc/example.conf` is stored at
`/etc/config-archive/etc/example.conf`. Archives may contain secrets.
Keep the directory private. Version 0 is the latest archived local copy.
Older copies rotate through 1 to 9. Reviewing a file can rotate the
archive even if you later skip it. Check the diff before restoring.

```sh
arise dispatch-conf --history /etc/example.conf
arise --pretend dispatch-conf --restore /etc/example.conf 0
arise dispatch-conf --restore /etc/example.conf 0
```

The final command shows a diff and waits for you to type `restore`.
It archives the current version before replacing the contents and retains
the current file's owner and permissions. Rerun `--history` after restoring.
The previous vendor defaults and pending updates stay separate. Restoration
requires an existing protected, unmasked file and a regular archive.
It refuses redirected paths and rechecks the inputs after confirmation.
The draft and restore operations support UTF-8 text up to 2 MiB.
Individual replacements are atomic. There is no session-wide rollback.

## Check the repaired system

Run `arise doctor vdb`, `arise doctor deps`, and
`arise --pretend revdep-rebuild`. Then run a small workload with the
affected interpreter, compiler, or service. A clean linkage scan can miss
a missing compiler backend.

`arise info --preserved-libs` and `arise --pretend preserved-rebuild` use
the preservation registry. A missing registry yields no registered
libraries. If the registry was lost, check the actual consumers before
removing any library. A versioned filename alone cannot establish that a
library was preserved.

After a merge, Arise checks the binaries named by matching
`NEEDED.ELF.2` records. The summary can miss consumers when those
records are absent or stale. Use `arise --pretend @preserved-rebuild`
for a full scan of installed files and a rebuild plan.

Run `arise --pretend --json preserved-rebuild` to inspect the affected
packages. Arise checks the installed slot against supported ebuilds.
When the slot is unavailable, review the reported consumers and any
suggested removal preview. If the linkage check fails, resolve the error
before considering removal.

If an unsupported EAPI blocks an ownership or linkage scan, use
`arise doctor vdb` to locate the record. Keep the record intact until a
manager that understands its EAPI can inspect it. Deleting the record
can leave files without a known owner.

## Check LLVM and Clang targets

Run `arise doctor llvm` or `arise --json doctor llvm`. The check reads
the installed database, LLVM's generated `Targets.def` and the dynamic
symbols imported by versioned Clang drivers. It works with a mounted
`ROOT` and requires no index. It never runs binaries from that root.
Status 1 means the inspection failed or found a problem. Static drivers
and drivers that delegate registration can require manual verification.

Arise 0.1.9 lists the affected slots in a rebuild preview when
inspection finds missing backends. JSON includes `rebuild_preview_targets`
in that case. A missing file, unreadable driver, or indirect linkage alone
does not qualify. The preview requires a suitable repository on the
affected system. Check `LLVM_TARGETS` before proceeding.

Updating Arise cannot change an installed compiler. On a trusted system,
check for a matching source first. For example, preview the affected
slot with `arise -p1 llvm-core/llvm:19 llvm-core/clang:19`. Check the
selected versions, target flags, and dependencies. If that slot has been
retired, resolve its consumers before migrating or removing it. A current
repository may have no 19.x ebuilds. Editing USE or IUSE in the VDB does
not enable a compiler backend.

After a reviewed source rebuild, repeat the doctor check and compile
a small program with the slot-specific compiler. For example, in an empty
temporary directory on a trusted host, run

```sh
/usr/lib/llvm/19/bin/llvm-config --targets-built
/usr/lib/llvm/19/bin/clang --print-targets
printf 'int main(void) { return 0; }\n' > check.c
/usr/lib/llvm/19/bin/clang check.c -o check && ./check
```

In a [disposable guest](testing/RESCUE_LAB.md#separate-metadata-from-a-working-compiler),
restoring two declarations cleared 20 dependency findings. Clang 19 still
failed to compile C. Replacing the compiler and backend libraries with a
source build restored all 19 requested targets. Native C and C++ worked
after reboot. The 19 unrelated dependency findings stayed unchanged.

## Trace a slot conflict after a package move

Start with `arise -puDN @world`. Look at the packages requesting incompatible
versions. A package may have changed categories while a local keyword rule
still names its old category. When Arise can trace a unique rule to the
installed package's repository, it shows the file, line, and proposed edit.
For example, a rule for `sci-misc/llama-cpp ~amd64` may need to become
`sci-ml/llama-cpp ~amd64`.

A verified preview tests the edit in memory. Review any deferred updates,
edit only the indicated rule if it still reflects your policy, and rerun
`arise -puDN @world`. No policy files are changed by the preview.
Use `arise doctor all` to check for other stale rules. Inherited masks
may be intentional. Check their source before changing local policy.

## Resolve an interrupted package

Run `arise recover status` with the original root and journal directory.
It shows all active journals and the three most recently updated finished
journals. Use `arise --json recover status` for the full list of summaries.
A committed operation finished. A rolled-back operation was already undone.
Neither needs a rollback. The count is the number of filesystem paths
recorded for recovery, including paths that did not exist before the change.
Package names come from recorded paths in the installed database. A journal
can cover both the old and new versions. Its update time is the last change
to a journal file.

An active operation may still be running. Let it finish if it is. Otherwise,
set `ID` to the abandoned operation's journal ID and preview that one
operation. Add `--verbose` to inspect just its recorded paths.

```sh
arise --pretend recover rollback "$ID"
```

Check the ID, root, and entry count. If they match the interrupted
operation and you want to undo it, run `arise recover rollback "$ID"`.
Check `arise recover status` again. Repeat for any other abandoned
operations. Preserve the journal store if a rollback fails.

An interrupted uninstall can leave a package missing from disk and the
installed database before removal commits. Journal rollback undoes that
unfinished step. Earlier committed removals stay in effect. To recover
those packages, [preview the original recovery set](#preview-a-rollback)
after resolving the journals. Review any new plan against the resulting
system.

## Preview a rollback

**Keep the binary that wrote your transaction journals.** Arise 0.1.0
uses journal format 6 and can recover older journals. Older readers
reject format 6, even for completed transactions. Before downgrading, run
`arise recover status` with the newer binary and resolve any unfinished
transaction. Keep the journal store intact. Format 6 preserves timestamps
outside the range of a single nanosecond counter and records whether the
extended attribute list was complete.

Keep the entire recovery store and its trust files. Editing a signed
manifest invalidates it. Check [reader compatibility](#verify-a-recovery-set)
before downgrading.

Preview the restore and any cleanup separately. Use the
original pre-update set printed by the install or resume command. Keep the
same root, VDB, world file, repository, and configuration options.

```sh
arise recover plan-rollback "$SET"
arise --json recover plan-rollback "$SET"
```

The preview verifies the signed set, substitutes the saved installed
records by package and slot, then compares runtime dependencies before
and after excluding matched additions. It never writes the VDB, restores
files, or removes packages.

**If the preview reports drift**, check the active repository and Portage
configuration first. For an install from one repository, Arise can use
the saved packages and planned additions to find the original package
directories and eclasses. Only an exact fingerprint match clears the
repository warning. Mixed repositories, missing directories, and package
moves can leave the comparison inconclusive.

Review the difference before authorizing it. If you accept the risk, use
the drift digest printed by the latest preview on the same root.

```sh
arise --approve-recovery-drift-sha256 "$DRIFT_SHA256" recover restore-set "$SET"
```

| Status | Meaning |
| --- | --- |
| `matched` | A signed commit receipt matches the current VDB record. |
| `unconfirmed` | The plan named the package but no commit receipt was found. |
| `changed` | The same version now has a different VDB record. |
| `absent` | The recorded version is gone. |

Only matched additions can appear in the suggested `--pretend uninstall`
command. The preview withholds it for new runtime failures, direct world
selections, or unsafe current ELF removal order. It conservatively keeps
selected slots across USE and subslot changes. Check system and custom sets
separately. A receipt checks package metadata and cannot detect every local
payload edit. Back up local data and review protected files before removal.

After restoring, repeat the preview to check the actual ELF consumers.
Review the exact uninstall targets separately. Drift approval only covers
restoration. Older sets have no addition receipts. An interrupted commit
can also leave a missing receipt. Never infer ownership from a matching
version alone. Each set covers its own plan. Check later sets if a retry
introduced new targets.

## Verify a recovery set

Arise uses built-in zstd for the payloads of automatic
recovery sets. Older bzip2 sets remain readable. The XPAK filename
can still end in `.tbz2`. Inspect the set through Arise. Capturing
original files requires read access even when recipe preflight passes.
On resume, Arise checks the original signed set named in the checkpoint.
Each package gets a fresh comparison of installed files and VDB evidence.
Matching archives are hard-linked after checking their original provenance
and verified before publication. The new set signs both the original
capture inputs and the new plan's fingerprints. It remains restorable if
the first set is pruned. A changed or missing file, changed permissions,
or a changed VDB record can require a fresh archive. Allow space for
those captures. A damaged matching archive stops publication.

Arise reports the number and size of archives linked on resume.
The manifest’s `original_capture` field identifies a reused archive.
Keep it with the set so Arise can verify its provenance.
Use `arise --verbose --resume` for each
decision and the first difference found. This runs the pending job.
Use `arise --json recover inspect-set PATH` for read-only inspection
of an already published set.

An unrelated merge can change the timestamp of a shared directory such
as `/usr/bin`. When only directory timestamps or sizes differ, Arise signs
the current values and the new payload digest in the set manifest and
links the original archive. During restore it checks the evidence and
applies the timestamps in staging before merging. The filesystem determines
directory sizes. File data, ownership, permissions, extended attributes,
and VDB records still have to match.

**Keep a compatible static binary with your backups.** Sets that use this
feature require a schema 2 reader. Arise 0.0.67 cannot restore them.
Cleanup sets use schema 3 to sign the world selections and require
Arise 0.1.8 or later. Other sets without directory updates use schema 1.
Keep the whole set and its trusted public key. An individual archive
lacks the updated directory records. Review drift separately for
each recovery set, including sets captured on resume.

Restoring a set preserves the original package checksum for an edited
file. A later restore can still recognize that edit. If a protected file
differs from both the backup and the installed default, look for a
pending update with `arise dispatch-conf`. Review it before accepting
the recovered version.

Inspect a set with `arise recover inspect-set PATH`. Resolve ambiguous
installed slots before applying a restore. A source update can fingerprint
selected packages and eclasses while standalone inspection fingerprints
repository identity markers. These scopes cannot establish a match. Review
the captured sources and current configuration before approving the exact
drift digest. The restore checks the whole replacement list again under
the VDB lock. An absent package uses new-install collision checks.
After a restore, reboot and
check the system before running `arise recover verify-set PATH`. New
records require a boot different from both capture and the transition to
pending verification. Older records only contain the capture boot ID.

## Protect a rollback point

Run `arise doctor storage` to check free space and see what the index,
private caches, journals, and recovery backups occupy. Shared files count
once. Permission errors make the total a lower bound. A warning about empty
index tables means that the affected generation may be unreadable. If the
active index works, a successful `arise index` with the fix replaces the old
rollback generation. Recovery sets are separate from the resolver index.

```sh
arise --pretend clean cache
arise config show recovery.keep
arise --pretend recover prune-sets configured
```

The last command lists verified sets eligible for removal. To protect one,
use its ID (the final directory name) and review the updated preview.

```sh
arise recover pin-set "$ID"
arise --pretend recover prune-sets configured
```

Run `arise recover prune-sets configured` only when satisfied with the
preview. It rechecks the store under lock and keeps the newest three
verified sets by default, plus all pinned, unverified, and unreadable
sets. A numeric count overrides the preference, including zero. Unpin
with `arise recover unpin-set "$ID"`. This makes a verified set eligible
for future pruning. It leaves the backup in place. Keep a current rescue
binary. Older versions reject the extra status field on pinned sets.
Only unreferenced
objects can be collected. No automatic pruning runs during upgrades.
