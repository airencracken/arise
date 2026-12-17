# Reproduce an installed dependency problem

Use [rescue_lab.py](../../scripts/rescue_lab.py) to preserve an installed
package database before repair. It needs Python 3.10 or later on the
analysis machine and an Arise binary with schema 1 JSON diagnostics.
A mounted target needs neither. Use an idle system or a read-only
filesystem snapshot. Stop any package jobs first.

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
