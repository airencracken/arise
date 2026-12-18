# PMS test results

The [tested source](https://github.com/airencracken/arise/tree/d7fbbdf26261eb0a24ae90c13ea61cfb1d863ba9)
is [Arise 0.1.0](https://github.com/airencracken/arise/releases/tag/v0.1.0) for EAPIs 7, 8, and 9. It uses
[Gentooling 4aa7e99](https://github.com/airencracken/gentooling/tree/4aa7e99f9a436ccd6d08046cf54c07c46b51589b).
The [chapter review](PMS_REVIEW.md#review-prose-by-chapter) is complete.
The [release criteria](PMS.md#release-criteria) still apply.

## Recorded checks

| Suite | Passed | What it checks |
| --- | ---: | --- |
| Gentoo PMS | 3,305 | Package selection, metadata, phases, helpers, merging, and removal |
| Interoperability | 65 | Exchanges with Portage, pkgcore, and their file formats |
| Recovery | 166 | Repair plans, transaction interruption, rollback, and rescue |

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

## Command helpers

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

The full Go suite ran on the split-usr desktop. Each of the three roots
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
`pms8.html` and `pms9.html`. The [source hashes](PMS_REVIEW.md#before-claiming-compliance)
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
GORACE=atexit_sleep_ms=0 GOFLAGS="-race -p=6 -parallel=8 -json" make -s test > events.jsonl &&
make test-pms test-interop test-recovery
```

The recorded Go run enabled the race detector and allowed 480 seconds
per package. The separate guest runs used static test binaries.

Five tests outside the three suites skipped in the race-enabled run. The
external binhost and package cache tests passed separately against
18,770 index entries and one local archive. The unprivileged worker passed
inside the guest. The other two entries were a subprocess helper and a
retired test for a relocated rebuild function.

Use [the exporter](../../scripts/pms_evidence.py) with `events.jsonl`,
the verbose guest log, and a new, empty output directory. It rejects failed
runs and missing, duplicate, or skipped required cases. Review the resulting
files before sharing them.

## Packaging rehearsal

The [publisher](https://github.com/airencracken/arise-release/tree/dee3bc5d6c37b65f7c6bee0c424f309e0ae7f1d4)
ran the full audit on the release commit and replayed it before tagging.
Portage tested the source ebuild and installed the binary ebuild in an
offline namespace. Arise then [built and installed itself](../../internal/rebuild/self_host_live_test.go)
with `USE=test` in a disposable root. The installed binary reported
`0.1.0`. The test also checked the completion script and saved environment.

The first self-install stopped when the temporary filesystem dropped
below Arise’s 1 GiB safety floor. The publisher now removes its private
Portage build directory before running the self-install. The retry
passed with the same artifacts and storage policy.

[Verify the static download](../rescue.md#get-arise-without-emerge)
before using it for recovery.

### Upgrade rehearsal before tagging

The [rehearsal build](https://github.com/airencracken/arise/tree/42c0c71b5c28010b6d9ef7a5fbc57bb4ddc93f04)
used an EAPI 8 ebuild staged locally for `0.1.0`. Two builds of the
dependency archive produced identical bytes.

We also tested a source upgrade with two build drivers. The
[0.0.67 driver](https://github.com/airencracken/arise/tree/v0.0.67)
and the candidate each installed `0.0.67` into a fresh root and
replaced it with the staged `0.1.0`. We verified the four source and
dependency archives against the overlay manifests. Both runs checked
`--version` after each install, the completion script, `CONTENTS`, and
the saved environment. Both removed the old database record.
These upgrades used the rebuild API directly with `USE="-test"`.

We repeated the selection check on the final release with `arise -pu sys-apps/arise`, the
host’s installed database, an isolated configuration, and the
[verified overlay](https://github.com/airencracken/arise-overlay/tree/52e922d38abca14c332fb5a9005c500d8eef606c). Both CLIs selected only the upgrade with
`sys-apps/arise ~amd64` in `package.accept_keywords`. Without that
entry, both proposed zero actions. The same 39 existing dependency
findings appeared in all four previews. No preview modified the host’s
installed packages.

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
