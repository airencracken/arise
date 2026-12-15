# Arise 0.0.66 validation

The following checks used disposable roots and read-only reference data on
Gentoo amd64. They leave the workstation's installed packages alone.

## Interrupted builds and recovery

Run `python3 scripts/check-parallel-resume.py ./arise` with a static build,
Bubblewrap and GCC. Six source packages run with two workers. After each of
the first two commits, SIGTERM interrupts the CLI. The original failure
reported an ordinary phase error. The repaired runs returned 130 twice,
then 0. Checkpoints retained five and four ordered actions, the requested
selections and parallelism. The test checks build log markers, world
publication, the final ELF files and checkpoint removal.

A recovery-set regression reproduced loss of a locally edited file in
/etc. Restore now honors CONFIG_PROTECT and CONFIG_PROTECT_MASK and
stages protected changes for dispatch-conf. Tests cover retrying with an
existing pending file, interrupted pruning and objects shared by retained
sets. Pruning moves a set out of the visible directory before deletion.
Reboot tests use simulated boot IDs. An actual power cut remains untested.

## Python rescue

Built CPython 3.14.10 from a Gentoo Manifest SHA512-checked source archive
using configure, make and altinstall. A fixture ebuild installed that build
inside a private root with a missing interpreter, a damaged extension
and two consumers recorded for 3.13. Interrupted a consumer build, removed
its exact ebuild and checked that resume refused to advance the checkpoint.
After restoring the recipe, `arise python-cleaner --resume --probe` completed.
Both consumers recorded python_targets_python3_14, the checkpoint cleared
and Python imported the repaired native extension. The full Gentoo Python
ebuild and a fresh stage3 migration still need separate coverage.

## Binary packages

The external binhost test read all 18,770 entries in a Gentoo index and
checked sys-apps/which-2.23 build 6 against SHA512, BLAKE2b and its signed
GPKG manifest using the local Gentoo release keyring. The signing key was
`534E4209AB49EEE1C19D96162C44695DB9F6043D`. Only one archive was checked.
Key rotation and download cancellation used a loopback server.

Tests also cover an archive left behind before Packages publication.
A retry must preserve its bytes and allocate a fresh build ID. A binary-only
three-package chain rejected absent and incompatible subslots and accepted
the matching chain in dependency order.

## Frozen world previews

Both programs used the same per-case repository, profile, world and VDB
with `--pretend --update --deep --newuse --complete-graph --backtrack=20 @world`.

| Fixture | Arise | emerge |
| --- | --- | --- |
| Two consumers retain a shared alternative | No actions | No actions |
| Retained alternative, first provider masked | No actions | No actions |
| Fresh selection, first provider masked | shared-2, second-1, client-1 | Same order |
| Additional malformed world entry `$invalid` | Exit 1, no actions | Exit 0, three actions for valid entries |

Arise stops when it cannot establish the requested selections. Inspect the
malformed entry with `arise maintain world --check` before planning again.

## Query performance

The [samples](../evidence/STABILIZATION_0.0.66.json) compare the published
0.0.65 binary with the static candidate on 1,292 installed records. Each
query ran in 11 fresh processes per tool after warm-up. Normalized answers
matched. Median installed-state time fell from 68.1 to 19.6 ms, filtered
history from 17.1 to 11.7 ms and versions from 12.0 to 9.3 ms. See the
[README](../../../README.md) for reference tools. These measurements cover
warm filesystem caches on one host. All three stretch targets remain open.
