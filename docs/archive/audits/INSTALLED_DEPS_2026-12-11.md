# Accounting for 101 installed dependency findings

The [earlier experiment](../../audits/FROZEN_WORLD_2026-12-11.md#repair-with-all-installed-records)
reconstructed 17 dependency fields on a copy of a Gentoo workstation.
It retained 1,292 installed records. Replaying its captured world plan
and auditing that copy identified three causes.

| Step | Findings left | What changed |
|---|---:|---|
| Original comparison | 101 | 92 atom failures, eight unsatisfied alternatives and one USE constraint |
| Correct provider subslot matching | 40 | Removed 61 false positives, no VDB changes |
| Reconstruct declarations on a disposable copy | 19 | Three metadata files changed, all 1,292 records retained |
| Simulate excluding eight obsolete virtuals | 5 | No new runtime failures |
| Simulate three reinstalls and one upgrade | 0 | Combined projected final state passed independent validation |

Only the first two corrections apply to the full installed inventory. The
last two rows are simulations. No packages were installed or removed.
The [machine-readable evidence](../evidence/INSTALLED_DEPS_2026-12-11.json)
lists the versions, plan results, input hashes and timing samples.

## Provider subslots

A provider with `SLOT=3` satisfies `dev-db/sqlite:3/3=`. A provider with
`SLOT=3/4` does not. The old independent validator compared the raw
subslot against the installed binding and rejected the first case. The
resolver could also miss rebuilds when a provider changed between an
implicit subslot and a different explicit one. Regression tests cover both
directions, equivalent spellings and a mismatched primary slot.

## Clang and LLVM

Clang 19 had a literal `${PYTHON_REQUIRED_USE}`. The earlier checker
treated that as a disabled flag. LLVM 19 lacked declarations for enabled
LLVM targets and ABI flags required by Clang. The September 8 snapshot
contained matching ebuilds and cache fingerprints. Using
`maintain vdb --from-repo` with `--restore-iuse` on the two exact versions
added 37 Clang and 34 LLVM declarations and reconstructed Clang's
REQUIRED_USE. File checksums confirmed those were the only three changes.
A repeat check had no repairs. This experiment establishes consistency
with cached declarations. The historical build flags and linked libraries
still need verification through rebuilds.

A fresh frozen world comparison after those changes produced 155 Arise
actions and 131 Portage actions, with the same 24 extra Arise reinstalls
for older build markers. Both plans had 19 pre-existing findings. Replaying
the capture offline reproduced the comparison byte for byte.

## Testing a repair without removing packages

1. `arise --json doctor deps --suggest` identified four consumers with
   visible same-slot sources and eight virtuals without them. Each of
   those eight had an empty CONTENTS file. Portage's independent pretend
   depclean selected all eight among 254 candidates. Only those eight
   were included in the removal experiment.
2. `arise doctor deps --without` with those exact versions showed five
   remaining findings and no introduced failures. Arise also verified
   the exact eight-package `--pretend uninstall` plan with zero conflicts.
3. On a second copy excluding just those eight, `arise --pretend --oneshot
   --complete-graph` for the four visible targets returned a verified plan
   with zero remaining violations. It upgraded the CPAN-Meta-Requirements
   virtual and reinstalled Getopt-Long, Module-Load and parent.
4. As a separate check, we took the four-action preview from the full copy
   and prepended the eight exact removals using their installed identities.
   Both `ValidateFinalState` and `ValidatePlanImpact` passed on that
   1,292-record input. This checks the combined projection independently
   of the filtered copy. The [execution audit](REPAIR_EXECUTION_2026-12-11.md)
   follows the same targets through installation, restore and a second repair.

## Warm command timings

Seven alternating pairs after a warm-up pair on the repaired 1,292-record
copy gave median wall times of 108.5 ms for `arise --json doctor deps` and
138.1 ms with `--suggest`. Every invocation used Bubblewrap with copied
inputs mounted read-only and networking disabled. Timing includes sandbox
and process startup, VDB scanning and JSON output. It excludes index
construction. Each run exited 1 for the same 19 findings and reproduced
its mode's reference output byte for byte. See the
[rescue guide](../../rescue.md#trace-installed-dependency-failures) for usage.
