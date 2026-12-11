# Python rescue and binary packages

This guide describes master after 0.0.64. Keep a copy of the
installed database, configuration, resume files and journals before repair.
On 0.0.64 a recovery preview can apply changes. Use the fixed build for
recovery previews.

## Find the first failing layer

| Symptom | First check | What to do with the result |
|---|---|---|
| Interrupted install | `arise recover status` | Inspect the affected journal before starting another transaction. |
| VDB entry without CONTENTS | `arise doctor vdb` | Restore ownership evidence from a matching backup or package. An empty file loses ownership data. |
| Invalid installed dependency or literal shell variable | `arise doctor vdb` | Inspect the reported package and field. Restore the exact installed metadata from a trusted backup or rebuild. Never evaluate the damaged text. |
| Python missing or damaged | `arise python-cleaner --check` | Look for missing slots, unusable executables and consumer rebuilds. |
| Executable present but Python fails to start | `arise python-cleaner --check --probe` | On a trusted system, check startup, standard library imports, version and free-threaded ABI. |
| Source build unavailable | `arise --pretend --usepkgonly --binpkg-respect-use dev-lang/python:3.14` | Substitute the policy slot and review the selected local binary and dependencies. |

For a mounted system, set both roots for a static check. The examples assume
the standard directory layout.

```sh
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise doctor vdb
ROOT=/mnt/gentoo PORTAGE_CONFIGROOT=/mnt/gentoo arise python-cleaner --check
```

A mounted root does not isolate execution. Use a trusted, appropriately
prepared environment such as a chroot for runtime checks and repairs.
Check repository, index, world, work and resume paths before mutation.
See [configuration paths](configuration-layout.md).

## Repair Python in stages

1. Run `arise python-cleaner --check`. This reads Portage configuration, VDB
   records and files without executing Python. Exit 0 means clean. Exit 1
   means findings or an inspection error. Exit 2 means invalid usage.
   With incomplete VDB records, resolve the reported issues first. The
   cleaner withholds the plan and orphan scan.
2. Run `arise python-cleaner --pretend` to resolve bootstrap and consumer
   groups. Add `--probe` to include installed interpreters that fail to start.
   Probes execute target code with a 30-second timeout each. Python runs
   with `-I -B`. Isolation flags do not sandbox imports.
3. Review the plan before `arise python-cleaner --fix`. Repeat `--probe` if
   the preview depended on it. Arise repairs interpreters first, regroups
   consumers after each transaction and checks rebuilt native extensions.
   It creates or updates the python-exec preference only after validation.
4. After interruption use `arise python-cleaner --resume` with the same
   ROOT, VDB, target policy and probe setting. Keep the executor checkpoint
   and its `.python-cleaner` companion together. Older companions lack the
   new root binding.
5. If a consumer has no ebuild, check for missing or stale repositories.
   Prefer restoring the repository or selecting a replacement. Only use
   `--resume --remove-unavailable` after reviewing the entire group.
   Arise requires each package to qualify as an orphan in a separate
   depclean check. The flag also works with `--fix`.
6. Run the check again. Old interpreters and unowned files remain for
   manual review. A successful repair can still leave findings.
   `arise --verbose python-cleaner --check` shows up to 1,000 paths and
   reports the number omitted. Never treat that list as a deletion command.

For automation use `arise --json python-cleaner --check` and the
[version 2 schema](schemas/python-cleaner-report-v2.schema.json).
`complete` describes inventory integrity, `needs_work` describes findings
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
`gpgv`. Legacy XPAK cannot meet this policy. A remote preview checks index
metadata only. Payload verification requires the actual archive.

Arise writes zstd GPKGs. The default `quickpkg` output is a separate
machine-bound recovery artifact. Keep a compatible decoder available
when preparing a rescue environment.

| Input compression | Reader |
|---|---|
| zstd, gzip, bzip2, uncompressed tar | Built into Arise |
| xz, lz4, lzip, lzop | Corresponding executable on PATH |

GPKG names its inner archives. A legacy XPAK file can have a `.tbz2`
suffix with another compressor. Arise checks the payload bytes and keeps
the XPAK trailer out of the decoder. A damaged stream must be reacquired.
Unsupported lifecycle hooks can still require a source build. See the
[compatibility matrix](compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
and [test evidence](audits/RESCUE_2026-12-11.md).

## Verify a recovery set

Inspect a set with `arise recover inspect-set PATH`. Resolve ambiguous
installed slots before applying a restore. The restore checks the whole
replacement list again under the VDB lock. After a restore, reboot and
check the system before running `arise recover verify-set PATH`. New
records require a boot different from both capture and the transition to
pending verification. Older records only contain the capture boot ID.
