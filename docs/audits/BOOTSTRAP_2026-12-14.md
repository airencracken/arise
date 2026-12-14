# Starting Portage without a backup

On six isolated copies of two old amd64 Gentoo systems, the usual
Python command failed to import Portage and the usual emerge command
failed to start. [Temporary launchers](../rescue.md#start-portage-without-a-backup)
passed both checks on all six. No package was installed or removed.
Neither system has a verified full upgrade yet.

## Startup tests

We used the [January 2022 and January 2024 stage3 images](HISTORICAL_RESCUE_2026-12-14.md)
and the same Gentoo repository revision,
`7ea131364b84fa7aa4e5ddb5e5712edac30b357b`. For each row we moved the
specified files aside in fresh copies of both images. Arise had no
backup path. The original files were never copied into the temporary directory.

| Files missing | How Arise started Python | 2022 | 2024 |
|---|---|---|---|
| Both python-exec dispatchers | Direct versioned interpreter | Passed | Passed |
| Portage's versioned Python executable | Compiled driver linked to libpython | Passed | Passed |
| Same executable and its versioned emerge script | Compiled driver and direct Portage import | Passed | Passed |

We ran the original commands first in a network-isolated Bubblewrap
namespace with dropped capabilities and a read-only root. Then we ran
a static Arise build inside it with private temporary filesystems.
`arise --json rescue bootstrap --create` returned a directory.
We ran its `python3 -I -B -c 'import portage'` and `emerge --version`.
The versions were Python 3.9.9 with Portage 3.0.30 and Python 3.11.7
with Portage 3.0.61. The version checks warned about the absent
repository as expected. Startup alone says nothing about build phases.

## Old Portage against the current tree

For the two copies missing both the interpreter and emerge script, we
mounted the repository read-only and gave Portage separate writable VDB
copies and disposable state, including an empty world file. Even a
Portage preview can process repository moves. We placed the temporary
directory first in PATH for these two commands only.

- `emerge --pretend --oneshot sys-apps/portage` exited 1 on both images.
  Portage reported that the installed gpgme could not be rebuilt.
- `emerge --pretend --update --deep @world` exited 0 on both. Both
  skipped the texinfo update because the available info-manual recipe
  required EAPI 9. The old profile also drew a deprecation warning.

## Arise world rehearsals

We ran `arise --json --deep simulate @world` against each original
inventory, then repeated it after applying reviewed `maintain moveinst`
plans to **separate copies** of the installed metadata. We used the
images' world files, their corresponding profiles in the test tree,
and a 15-second resolver timeout. The move checks found 53 affected
records in 2022 and seven in 2024. Both follow-up checks were clean.

| Inventory | New names detected among cleanup candidates | Runtime findings after update | With extra targets | After hypothetical cleanup | Packages to recheck |
|---|---|---:|---:|---:|---:|
| 2022 | jinja2, setuptools-scm | 13 | 13 | 3 | 5 |
| 2022 after moves | None | 10 | 10 | 0 | 5 |
| 2024 | jinja2 | 26 | 25 | 1 | 11 |
| 2024 after moves | None | 25 | 24 | 0 | 11 |

Only the 2024 rehearsal added a target, `dev-lang/python:3.11`. All
five 2022 candidates and all eleven 2024 candidates had consumers
**before** the projected update. Removing them first would break those
systems. See the [recorded projections](../evidence/BOOTSTRAP_2026-12-14.json)
for the packages and their current consumers.

All four simulations exited 1. The 2022 update required six blocker
removals including udev. OpenSSL 3.5.10 also needed the old OpenSSH
out of the way before installation. The 2024 update required a
perl-core/Math-BigInt removal. No rehearsal proved safe sequencing of
those replacements, successful builds or the linkage of future binaries.

## Blocker replacement rehearsal

We repeated both original inventory simulations against the same index,
using copies of the installed metadata, profile settings and world files.
The [recorded transitions](../evidence/BLOCKER_TRANSITIONS_2026-12-14.json)
follow the listed install order. The executor builds the requester before
unmerging its blockers. For each unmerge we compared the runtime findings
immediately before and after it and checked again after the merge.

| Image | Step | Removed package | New findings | Still present after merge |
|---|---:|---|---:|---:|
| 2022 | 47 | perl-core/Encode | 1 | 0 |
| 2022 | 57 | perl-core/Scalar-List-Utils | 1 | 0 |
| 2022 | 207 | sys-libs/e2fsprogs-libs | 1 | 0 |
| 2022 | 261 | sys-apps/systemd-tmpfiles | 1 | 1 |
| 2022 | 261 | sys-fs/udev | 1 | 1 |
| 2022 | 270 | perl-core/CPAN | 1 | 0 |
| 2024 | 252 | perl-core/Math-BigInt | 1 | 0 |

The old virtuals for tmpfiles and udev could not use systemd-utils.
A local trial advanced their planned replacements from steps 277 and 281
to 262 and 263. Both met their prerequisites, passed the build dependency
check and eliminated a finding without introducing another. This trial
assumes success at all prior steps, including the unresolved OpenSSH
blocker before OpenSSL at step 86. Both previews still exited 1.
No builds, removals, service tests or changes to the actual order took place.
