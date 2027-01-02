# PMS test results

We tested [Arise 0.1.15](https://github.com/airencracken/arise/releases/tag/v0.1.15)
at [654652b](https://github.com/airencracken/arise/tree/654652b984bf52ca36b9c87ee00320719d3e3369)
with [Gentooling 0.14.0](https://github.com/airencracken/gentooling/tree/v0.14.0)
for EAPIs 7, 8, and 9.
The [chapter review](PMS_REVIEW.md#review-prose-by-chapter) is complete.
The [release criteria](PMS.md#release-criteria) still apply.

In a separate 0.1.15 rehearsal, a fresh build dependency cycle blocked
`@world`. We applied the proposed temporary USE rule in a disposable
root, installed the first package, removed the rule, and updated again.
The original flag and world selection were restored. A final preview
found no further actions. [Repeat the rehearsal](../../scripts/check-bootstrap-plan.py).

## Recorded checks

| Suite | Passed | What it checks |
| --- | ---: | --- |
| Gentoo PMS | 3,305 | Package selection, metadata, phases, helpers, merging, and removal |
| Interoperability | 80 | Exchanges with Portage, pkgcore, and their file formats |
| Recovery | 180 | Repair plans, transaction interruption, rollback, and rescue |

[Download the recorded Go events](pms-run.jsonl) and
[guest results](pms-guest.txt). The events include a successful result for
each required test and its package, and the observed table values. Unrelated
build logs and the host environment are omitted. The
[current matrix](../../COMPATIBILITY.md#test-matrix) lists tests by name
and links to their source. It can change after a recorded run.

The [profile policy run](PMS_PROFILE.md) includes 22 new portable cases for
inherited rule removal and three Arise tests for repeated parents and
local overrides. [Compare the results](DIFFERENCES.md#profile-policy) or
[download the inputs](pms-profile-inputs.jsonl).

The [review inventory](PMS_REVIEW.md) covers 1,056 references, 317 conditional
phrases, 17 footnotes, and 97 other wording matches. The
[instruction map](pms-steps.tsv) associates 598 algorithm instructions and
108 variable descriptions with tests. The [passage inventory](pms-passages.tsv)
covers 2,732 reviewed passages with none open. These inventories overlap.
Their counts cannot measure a percentage of compliance.

## World update and rebuild previews

The PMS ordering tests use `--strictness=pms`. In the 0.1.9 comparison,
Arise defaulted to [`portage` ordering](PMS.md#which-mode-these-results-cover). We compared
both modes with Portage 3.0.83 on the amd64 23.0 split-usr desktop profile
at Gentoo revision `5e8d5cca04e4d8957394fea48a0f5e61f166d95b`.

| Preview | Default Arise and emerge | Arise with PMS ordering |
| --- | --- | --- |
| `-puDN @world` | Same 74 package versions | 46 actions, 28 deferred |
| `-pe @world` | Same 1,062 package versions | Refused with 14 ordering conflicts |

Both default Arise plans warned about ten packages whose removal hooks
could lose a dependency. We compared package versions only. Neither
preview executed the plan. In a [disposable root](../../scripts/check-world-cycles.py)
the default completed the upgrade in one transaction. PMS mode staged
the upgrade by removing nine packages, restoring them as part of a
13-action plan, and verifying that no replacement cycles remained.

## Command helpers

The [live comparison](../../internal/phaseproto/version_live_test.go) found
one difference in 5,598 version helper results per EAPI. For `ver_cut 0- ___`,
Arise prints an empty line because the input has no components. Portage
prints `___`. [Compare both with pkgcore](PMS.md#compare-list-and-version-helpers).

The [image tests](../../internal/phaseproto/image_commands_test.go) check
installed bytes, modes, and destinations with and without a Prefix.
They also check default patching and testing with read-only ebuild
variables. A case-insensitive shell setting no longer makes an exclusion
for `Guide` prevent compression of `guide`.

`fperms` and `fowners` resolve reference files inside the image and check
link targets before changing attributes. `fowners -h` can change the link
itself. For recursive operations, Arise checks the paths that GNU
`chmod` and `chown` can reach. For example, `fperms -Rh` can enter a
directory through a command-line symlink even though `-h` skips the
referent’s own mode. The tests allow links within the image, reject
escapes through a second directory and verify that an earlier operand
stays unchanged on rejection. The checks assume the tree stays stable
between validation and execution.

Read-only ebuild globals named `path` and `variable` used to break all
four sandbox helpers. Arise now keeps the worker’s temporary names in
the reserved namespace. The [sandbox tests](../../internal/phaseproto/sandbox_commands_test.go)
run child processes under Gentoo sandbox. They check that an allowed
read or write works, a predicted write fails quietly, and a denied read
reports a violation. Unmodified policy controls reject both operations.

The [command probes](DIFFERENCES.md#command-exit-status) compare recorded
statuses from shell functions, external commands, and pipelines. The
[Arise test](../../internal/phaseproto/command_status_test.go) checks
the staged file byte for byte against the [recipes](pms-command-status.jsonl).
[Download the staged results](pms-command-results.json).

## Saved profile variables

All six [source and signed binary checks](../../internal/rebuild/saved_profile_test.go)
passed. Each builds with one profile and removes the package under another.
The binary tests also install into a separate root under the second
profile. Both paths preserve the build-time `USE_EXPAND` list, its
visibility to child processes, and an ordinary profile value.

[Download the three recipes](pms-saved-profiles.jsonl) and
[staging results](pms-saved-profile-results.json), or
[compare the three managers](DIFFERENCES.md#saved-profile-variables).
The separate [saved environment replay](PMS_STATE.md) passed 18 cases
using Portage and pkgcore environments, including package moves.

```sh
go run github.com/airencracken/gentooling/cmd/pmssavedprofile > profiles.jsonl &&
    cmp profiles.jsonl docs/compatibility/pms-saved-profiles.jsonl
go test -count=1 ./internal/rebuild -run '^TestPMS(SavedProfile|ImplicitIUSE)$'
```

## Ebuild phases

The [nine source fixtures](pms-phase-order.jsonl) cover EAPIs 7–9 with
tests enabled, disabled by the user, and restricted by the package.
Each starts from an empty Prefix, installs `1-r1`, upgrades to `2`,
reinstalls `2`, downgrades to `1-r1`, and removes it. Arise checked the
trace written by the hooks, including the old package’s removal hooks
between the new package’s `pkg_preinst` and `pkg_postinst`. The worker
reports `pkg_pretend` separately because it cannot save state.

The default `src_test` now stops when a recursive make fails.
[Compare the 12 inputs](pms-test-targets.json) or
[see which targets ran](DIFFERENCES.md#recursive-make).

```sh
go run github.com/airencracken/gentooling/cmd/pmsphaseorder > phase-order.jsonl &&
    cmp phase-order.jsonl docs/compatibility/pms-phase-order.jsonl
go test -count=1 ./internal/rebuild -run '^TestPMSSourcePhaseOrder$'
```

## Dependencies

The resolver and final-state verifier passed all [378 USE dependency
cases](pms-use-deps.jsonl). Each EAPI has 126 cases covering the six
forms, both defaults, declarations, caller state, and combined requirements.
[Compare the results](pms-use-dep-results.json) or
[inspect the eight differences](DIFFERENCES.md#use-dependencies) that
repeat across EAPIs.

The index, compact snapshot, and build checks now validate `HOMEPAGE`.
EAPIs 7 and 8 permit all-of and USE-conditional groups. Even an inactive
condition needs a declared or implicit flag. EAPI 9 expects a URI list.
The resolver falls back to the full index for older compact snapshots.

`make test-live-dependency-flags` passed on 33,471 Gentoo records,
86,181 dependency fields and 551,453 flag references.

## Ebuild metadata

Arise, Portage 3.0.82.2, and pkgcore 0.12.47 matched the expected values
on all [nine inputs](pms-metadata.jsonl). A nested eclass supplies the
description, slot, homepages, and build dependency. The three variants
per EAPI leave `RDEPEND` unset, set it to an empty value, or supply an
explicit runtime dependency. They also check which phases the ebuild
and its eclasses define, including `-` when there are none.

[Inspect the Portage and pkgcore values](pms-metadata-results.json).
The comparison reads inherited names from the eclass cache and ignores
order for `INHERITED`, `IUSE`, and `DEFINED_PHASES`. A missing `RDEPEND`
and an empty one both mean no runtime dependencies here. The Arise
observations are checked by `TestPMSMetadataCorpus` in the Go events.

Arise now keeps indirect eclasses even when a shorter `INHERITED` list
follows the cache digest pairs. A separate build test changes the
description, homepage, or inherited names during `src_install`. Arise
rejects all nine changes before publishing files or installed records.
The saved environment still tracks lifecycle hooks added or removed
during installation. These build checks cover Arise only.

Run the [comparison](../../scripts/compare_metadata.py) on a Gentoo host
with `egencache` and the pkgcore Python module. It sources the checked-in
ebuilds in temporary repositories. Use trusted inputs only.

```sh
go run github.com/airencracken/gentooling/cmd/pmsmetadata > metadata.jsonl &&
    cmp metadata.jsonl docs/compatibility/pms-metadata.jsonl
go test -count=1 ./internal/metadata ./internal/integration ./internal/rebuild \
    -run '^TestPMS(CacheInheritance|MetadataCorpus|MetadataInvariance)$'
python3 -B scripts/compare_metadata.py > metadata-results.json
```

Run `make test-live-metadata` against a synced Gentoo tree. On the
2026-12-14 snapshot, Arise and Gentooling read the expected inherited
names from all 33,471 cache records. The [tree check](../../internal/metadata/cache_live_test.go)
also passed Arise a shorter legacy list before and after the digest pairs
for each of the 27,714 entries with multiple eclasses. Both orders
preserved the full list.

The same target separately evaluated 24 ebuilds per EAPI, including
each edition’s largest cache entry, and compared a temporary overlay
with Portage. The full-tree check reads caches. Only the sample and
overlay checks source ebuilds.

The Portage metadata comparison checks the exact EAPI string. The
live comparison passed for GCC, Portage, Python, glibc, and OpenSSL. Run
`go test -tags=live_portage -count=1 -v ./internal/integration -run '^TestAllComparisons$/^CompareMetadata$'`
on a Gentoo host to repeat it.

## Where the tests ran

The full Go suite ran on the split-usr desktop. In the recorded
environment comparison, each of the three roots
passed 1,145 worker cases and matched Portage’s global USE flags exactly.
The merged roots used read-only stage3 filesystems. Neither init system
booted. [Download the profile and Bash results](pms-environments.txt)
or [repeat the checks](PMS.md#compare-alternate-environments).

| Environment | Result |
| --- | --- |
| Split `/usr` desktop | 232 flags matched, 1,293 installed records checked |
| Merged `/usr` OpenRC stage3 | 153 flags matched, 292 installed records checked |
| Merged `/usr` systemd stage3 | 155 flags matched, 317 installed records checked |
| Bash 4.1 | Rejected all three EAPIs |
| Bash 4.2 | 378 cases for EAPI 7, rejected 8 and 9 |
| Bash 5.0 | 759 cases for EAPIs 7 and 8, rejected 9 |
| Isolated ext4 guest with a minimal enforcing SELinux policy | Six ownership and labeling cases |
| Unprivileged build guest | The unpack phase ran as UID 250 with a writable home |

A [separate guest test](../../internal/rebuild/userpriv_guest_test.go)
checked `RESTRICT="keep? ( userpriv )"` on the same worker code. With
`FEATURES=userpriv`, the phase ran as UID 250. Enabling `keep` retained
UID 0. All six cases checked real and effective UIDs.

Another 18 guest cases checked root credentials and read and write
access to protected files in `ROOT` for setup, preinst, postinst, prerm,
postrm, and config. Setup also modified a protected file outside the
build and target trees. Preinst modified one inside `D`. The guest used
temporary files and a read-only system disk.
[Download the transcript](pms-userpriv.txt) or
[repeat the probe](PMS.md#verify-userpriv).

A full Gentoo SELinux installation and a bootstrapped Prefix have separate
[environment checks](PMS.md#compare-alternate-environments).

## Replay the evidence

Use the audit scripts and manifests from the same revision as this report. Put the three Gentoo HTML editions
[7](https://projects.gentoo.org/pms/7/pms.html),
[8](https://projects.gentoo.org/pms/8/pms.html), and
[9](https://projects.gentoo.org/pms/9/pms.html) in `spec/` as `pms7.html`,
`pms8.html`, and `pms9.html`. The [source hashes](PMS_REVIEW.md#before-claiming-compliance)
identify the snapshots. Choose a new output filename for each replay.

```sh
D=docs/compatibility
python3 -B scripts/pms_audit.py --spec-dir spec --require-reviewed-prose --all-tracks \
    --events "$D/pms-run.jsonl" --guest-log "$D/pms-guest.txt" \
    --userpriv-log "$D/pms-userpriv.txt" \
    --observations observations.jsonl &&
go run github.com/airencracken/gentooling/cmd/pmstables \
    "$D/pms-cells.tsv" < observations.jsonl
```

Of 650 comparisons, 574 check observations, 37 concern inactive features,
and 39 cover permissions the specification allows. The
[assertion index](pms-assertions.tsv) explains which test supplied each value.

## Run the suites yourself

Use a clean checkout of the tested revision. Keep temporary test files
under `/tmp` on Gentoo. Several fixtures write outside their build tree,
which Gentoo’s sandbox can deny in a private home directory. The Go
suite and [guest checks](PMS.md#check-installed-files) run separately.

```sh
go mod verify &&
make build test-worker &&
TEST_TIMEOUT=480s GOFLAGS="-race -p=6 -parallel=8 -json" make -s test > events.jsonl &&
make test-pms test-interop test-recovery
```

The race detector run passed in 93 Go packages with an 8-minute timeout
per package. The separate guest runs used static test binaries.

Six tests outside the three suites skipped in the race run. Three passed
separately under the race detector with a saved binhost index of 18,958
entries and three signed archives for Clang, Firefox, and htop. The tests
verified the signatures, compared local lookups with a full inventory,
and checked the install plans.
They did not install those archives. The unprivileged worker passed in a
guest where the `portage` user could not traverse the launch directory.
The other two entries were a subprocess helper and a retired test for
a relocated rebuild function.

Use [the exporter](../../scripts/pms_evidence.py) with `events.jsonl`,
the verbose guest log, and a new, empty output directory. It rejects failed
runs and missing, duplicate, or skipped required cases. Review the resulting
files before sharing them.

## Large kernel merges and interrupted updates

The [descriptor limit regression](../../internal/merge/needed_limit_test.go)
forces a failure after ELF inspection, checks rollback, and retries the
merge. We also copied 4,034 real kernel modules into a disposable image.
With a limit of 48 open files, 0.1.9 rolled back the forced failure and
then recorded all 4,034 modules in both dependency files on retry.

In a separate three-package install rehearsal, 0.1.7 ran out of file
descriptors on the second package, which contained 256 ELF objects.
Automatic rollback failed. We previewed and rolled back its journal in a
fresh 0.1.7 process. Under the same 96-file limit, the static 0.1.9
binary resumed the two remaining packages. The first package stayed in
place, all three world selections were saved, and no active journal remained.

With one active journal and 300 finished operations, `recover status`
went from 1,210 lines to 23. Verbose output included all 301 journals,
and the JSON summaries were byte-for-byte identical.

## Cleanup and recovery

In a [Maize 0.2.0 guest](https://github.com/airencracken/maize/tree/v0.2.0/scripts),
we mounted an LVM root inside LUKS2 with a Gentoo Prefix at
`/mnt/opt/gentoo`. Changing the mount invalidated the first repair plan.
After a fresh preview and approval, Arise restored three paths from the
backup. The rescue check went from three findings to zero. This fixture
checks file restoration only.

In a separate [Btrfs rehearsal](https://github.com/airencracken/maize/blob/v0.2.0/docs/rehearsal.md#snapshot-recovery),
Arise restored a missing `cat` from a read-only snapshot. Maize booted
a writable snapshot of the repaired root in QEMU and received confirmation
from guest init. The nested home subvolume needed its own snapshot.

The [disposable-root rehearsal](../../scripts/check-cleanup.py) removed an
application and its private dependency while keeping a shared dependency
and an older orphan with broken metadata. It rejected stale approval and
checked that install-only flags left world selections and payloads intact.
We interrupted a removal, rolled back the active journal, and restored the
batch. A separate undo preserved a later world edit. After a world update,
the recorded cleanup scope removed one new orphan and left the older one
for a separate review.

## Packaging rehearsal

The [release tool](https://github.com/airencracken/arise-release/tree/259cb37fbe9a8607558ef6ad7254ca3d9951f1a5)
checked the pinned commit and both release archives. Portage tested the
source ebuild and installed the binary ebuild in an offline Bubblewrap
namespace. Portage could not create additional nested namespaces inside it.
Arise [built and installed itself](../../internal/rebuild/self_host_live_test.go)
with `USE=test` in a disposable root. The installed binary reported
`0.1.14`. The test also checked the completion script and saved environment.

All 16 binary package cases passed under the race detector. These
covered zstd, gzip, bzip2, xz, lz4, lzip, lzop, and uncompressed packages
in ordinary and Prefix roots.

### Testing keyword rehearsal

We ran the 0.1.14 source ebuild’s TUI-enabled executable in a network-isolated
namespace with six repositories and a split-usr desktop profile. We hid the
installed records for Rakudo, NQP, MoarVM, and mimalloc, and used a temporary
copy of the keyword settings without their exceptions.

The [Rakudo preview](../stuck-updates.md#review-testing-keywords) and
Explore proposed the same three exact versions from Gentoo. After accepting
only Rakudo in the copy, the next preview proposed NQP and MoarVM. After
accepting NQP, it proposed just MoarVM. All three previews predicted four
installs and zero removals and reported 39 pre-existing validation issues.
With the three entries in place, a fresh preview selected mimalloc 3.4.5
and MoarVM, NQP, and Rakudo 2026.09. No packages were installed.

### Upgrade from 0.1.10

With 0.1.10 installed, we previewed `arise -pu sys-apps/arise` using 0.1.10,
0.1.13, and 0.1.14. We mounted the host read-only, substituted the staged
overlay, and built a private index of all six repositories. With
`sys-apps/arise ~amd64` accepted, all three proposed just the upgrade to
0.1.14 and kept `tui` enabled. With that exception hidden, all three left
the installed version alone.

### Earlier overlay checks

We tested `arise -pu sys-apps/arise` with thirteen versions from 0.1.0
through 0.1.12 against [overlay commit 65d4e39](https://github.com/airencracken/arise-overlay/tree/65d4e39e884417f803467a9048fb33ea7ec19fa0).
With 0.1.10 installed, all thirteen offered a single upgrade to 0.1.12
when `sys-apps/arise ~amd64` was accepted. Stable keywords alone produced
zero actions. All 26 previews reported the same 39 pre-existing dependency
findings.

We repeated the preview with 0.1.10, 0.1.11, and 0.1.12 using the host’s six
repositories, split-usr desktop profile, and package settings. The host
was mounted read-only with the staged overlay in place of the installed
checkout. All three versions proposed just the Arise upgrade and kept `tui`
enabled.

### Dashboard checks for 0.1.12

Portage installed all four combinations of the `tui` and `pie` USE flags
from the GitHub source archive in isolated build directories. Each build
and the static rescue binary saved a draft. All five agreed on the package
actions when they reopened each draft, including previews that dropped
a request. No packages or USE rules changed during those previews.

In a separate 0.1.11 [three-boot rehearsal](../testing/RESCUE_LAB.md#resume-a-dashboard-install),
we interrupted the dashboard after one package committed. The CLI resumed
only the remaining install. A separate removal never started. On the
third boot, the dashboard showed no remaining world updates.

The [rescue launcher checks](../../scripts/rescue_launch.py) ran the
extracted binary with Python missing, with a broken Python symlink, and
with a working launcher. Phase queries also worked after the launcher
was replaced or removed during a build.

[Verify the static download](../rescue.md#get-arise-without-emerge)
before using it for recovery.

## Where implementations differ

The [library helper comparison](DIFFERENCES.md#library-destinations) found
six differences in 27 inputs. Each involves the distinction between an
unset variable and a variable with an empty value.
[Download the inputs and destinations](library-destinations.tsv) or
[browse the other disagreements](DIFFERENCES.md).

The [interactive package comparison](DIFFERENCES.md#interactive-source-packages)
checks four USE and PROPERTIES combinations per EAPI. Arise and emerge
marked the same six active cases. pmerge selected the same versions
without a marker. All 12 cases passed Arise preflight. Three installed
configuration tests verified that `pkg_config` could read a reply.
[Download the 12 comparisons](interactive-plans.tsv).
