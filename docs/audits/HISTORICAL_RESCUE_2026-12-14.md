# Historical Gentoo rescue trials

With just the Python 3.11 executable missing from a January 2024
stage3, every [effort level](../rescue.md#choose-how-far-to-search)
found the same nine-action plan in two attempts. A separate install
preview reproduced all nine actions in order. The test stopped at
planning. It did not run the old binaries, build packages, install
anything or verify that a repaired system could boot.

## Results

Each cell represents one CLI run with a ten-second resolver deadline.
The [36 samples](../evidence/HISTORICAL_RESCUE_2026-12-14.json) include
startup, inventory and opening the index on a Ryzen 7 PRO 4750U.
Other tests were running during parts of the trial. These are observations
from one run per case. We did not measure Portage here.

| Input and request | Quick | Normal | Deep | Exhaustive |
| --- | --- | --- | --- | --- |
| 2024 missing Python 3.11 | 0.784 s | 0.776 s | 0.762 s | 0.921 s |
| 2024 missing Python 3.11 and its emerge script | blocked | deadline | deadline | deadline |
| 2022 missing Python 3.9 | deadline | deadline | deadline | deadline |
| 2022 missing Python 3.9 and its emerge script | blocked | deadline | deadline | deadline |
| 2022 stage3 world | 6 removals | 6 removals | 6 removals | 6 removals |
| 2024 stage3 world | 1 removal | 1 removal | 1 removal | 1 removal |
| September 2026 stage3 world | 133 actions | 133 actions | 133 actions | 133 actions |
| September host VDB, 1,266 records, world | invalid VDB | invalid VDB | invalid VDB | invalid VDB |
| December host VDB, 1,292 records, world | invalid VDB | invalid VDB | invalid VDB | invalid VDB |

Only the timed successes in the first row and the 133-action previews
passed validation. A deadline stopped the search early. A blocked search
finished without a validated plan. Neither proves a repair impossible.
Each invalid host snapshot had 18 malformed dependency fields in eight
packages. Planning stopped at the first invalid record and recommended
`arise doctor vdb`.

The 2022 world update required removing CPAN, Encode, Scalar-List-Utils,
systemd-tmpfiles, udev and e2fsprogs-libs. The 2024 update required
removing perl-core/Math-BigInt. Arise now reports the exact versions
and the packages declaring those blockers. It refused both updates
because rescue install stages cannot perform those removals.

## What changed for Python

Before the retry, quick used all five attempts in 2.087 seconds and
the higher levels reached the ten-second deadline. None found a plan.
The direct attempt failed on virtual/perl-CPAN. The retry used installed
dependencies for packages that would remain in place and today's
recipes for builds. A VDB record with five empty dependency fields
also stays empty when a recipe gains dependencies.

The recommended stage targeted `dev-lang/python:3.11`. It updated
elt-patches, autoconf-wrapper, automake-wrapper, zlib and Python
(3.11.7 to 3.11.18). It also added autoconf, automake, mpdecimal and
virtual/zlib in new slots. There were no policy edits or removals.
**This plan cannot be applied automatically.** Those four slots have
no previous installed instance for rescue to back up. The default
adaptive search agreed with the four explicit levels.

The remaining cases exposed installed-only Python consumers. The
2022 repair could not preserve the Python 3.9 dependency of
dev-python/setuptools_scm on packaging. The 2024 case with two
missing files could not preserve the Python 3.11 dependency of
dev-python/nspektr on jaraco-context. In an additional trial with a
90-second deadline, normal used all 40 attempts on each of these three
cases without finding a verified plan.

## Inputs and reproduction

The unpacked amd64 images came from
[gentoo/stage3 20220131](https://hub.docker.com/r/gentoo/stage3/tags?name=20220131)
and [20240129](https://hub.docker.com/r/gentoo/stage3/tags?name=20240129).
The manifest and compressed layer SHA-256 digests were checked before use.

| Image | Manifest | Layer |
| --- | --- | --- |
| 20220131 | `3fc072d68f41baad53cddc7ee3f625573cda50296c4162a3f4db17c22d3357b0` | `ed41da43dc9f575cc78b1143ee64bb4369fa17a388092ffbeb15f825ed858c61` |
| 20240129 | `d8513152c76b2888f6f6786b198f6dfb5dd202287776bef98dd5a87582951283` | `e8722222440d2eed165ec845bd2c93282b4b17a9497540f9281efc03c6b33d32` |

Both unmodified package inventories (240 and 281 records) passed
`doctor vdb`, `doctor deps` and `doctor rescue`. Automatic quick planning
proposed no work on either. Extraction omitted privileged device nodes
in the 2024 image. For each damage trial, rename only the relevant
`usr/bin/python3.X` in a disposable copy and, for the second case,
`usr/lib/python-exec/python3.X/emerge`. Leave the alternate interpreter
and VDB intact. The two host snapshots supplied metadata only.

The test used the current Gentoo index with the local tree at
`7ea131364b84fa7aa4e5ddb5e5712edac30b357b`. Copy the image's
`etc/portage` to a private configuration directory and point its
`make.profile` symlink to the corresponding profile in the test
tree (`default/linux/amd64/17.1` for these two historical images).
Use absolute paths for the copy, configuration and index. Alternate
roots do not isolate program execution. Keep these trials read-only.

```sh
preview() {
    ROOT="$image" PORTAGE_CONFIGROOT="$image" arise --json \
        --resolver-timeout=10s --portage-config-root="$config" \
        --vdb-dir="$image/var/db/pkg" --world-file="$image/var/lib/portage/world" \
        --db="$index" "$@"
}
preview doctor rescue
preview rescue plan --effort quick
preview rescue plan --effort quick @world
```

Repeat with normal, deep and exhaustive. For the damaged 2024 image
with only Python missing, compare the stage actions to this preview.

```sh
preview --pretend --deep --complete-graph --dynamic-deps=false --oneshot install dev-lang/python:3.11
```
