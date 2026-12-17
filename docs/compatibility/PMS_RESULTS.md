# PMS test results

The [tested source](https://github.com/airencracken/arise/tree/7c44d014934a009b1f11514bf555d12ba3992fb1)
is a development build for EAPIs 7, 8 and 9. It uses
[Gentooling e003576](https://github.com/airencracken/gentooling/tree/e003576da4a4bce77a4927ab622501e29e65da8e).
The [release criteria](PMS.md#release-criteria) still require review of
declarative rules outside the wording inventories and dynamic EAPI readers.

## Recorded checks

| Suite | Passed | What it checks |
| --- | ---: | --- |
| Gentoo PMS | 3,194 | Package selection, metadata, phases, helpers, merging and removal |
| Interoperability | 64 | Exchanges with Portage, pkgcore and their file formats |
| Recovery | 166 | Repair plans, transaction interruption, rollback and rescue |

[Download the recorded Go events](pms-run.jsonl) and
[guest results](pms-guest.txt). The events include a successful result for
each required test and its package, and the observed table values. Unrelated
build logs and the host environment are omitted. The
[current matrix](../../COMPATIBILITY.md#test-matrix) lists tests by name
and links to their source. It can change after a recorded run.

The [review inventory](PMS_REVIEW.md) covers 1,056 references, 317 conditional
phrases, 17 footnotes and 97 other wording matches. The
[instruction map](pms-steps.tsv) associates 598 algorithm instructions and
108 variable descriptions with tests. These categories overlap. They
cannot be added together to estimate a percentage of compliance.

## Where the tests ran

The new host run includes 15 [interactive package cases](DIFFERENCES.md#interactive-source-packages)
on the split-usr desktop. The guest checks also used fresh test binaries. The stage3 and alternate Bash rows describe the
[previous build](https://github.com/airencracken/arise/tree/dd20bac1c14924c2a271ad3974f013b418c0e32f).

| Environment | Result |
| --- | --- |
| OpenRC stage3 and systemd stage3 | 1,115 worker cases per environment |
| Bash 4.1 | Rejected all three EAPIs |
| Bash 4.2 | 368 cases for EAPI 7, rejected 8 and 9 |
| Bash 5.0 | 739 cases for EAPIs 7 and 8, rejected 9 |
| Isolated ext4 guest with a minimal enforcing SELinux policy | Six ownership and labeling cases |
| Unprivileged build guest | The unpack phase ran as UID 250 with a writable home |

A [separate guest test](../../internal/rebuild/userpriv_guest_test.go)
checked `RESTRICT="keep? ( userpriv )"` on the same worker code. With
`FEATURES=userpriv`, the phase ran as UID 250. Enabling `keep` retained
UID 0. All six cases checked real and effective UIDs.
[Download the transcript](pms-userpriv.txt) or
[repeat the probe](PMS.md#verify-userpriv).

A full Gentoo SELinux installation and a bootstrapped Prefix have separate
[environment checks](PMS.md#compare-alternate-environments).

## Replay the evidence

Use the audit scripts and manifests from the same revision as this report. Put the three Gentoo HTML editions
[7](https://projects.gentoo.org/pms/7/pms.html),
[8](https://projects.gentoo.org/pms/8/pms.html) and
[9](https://projects.gentoo.org/pms/9/pms.html) in `spec/` as `pms7.html`,
`pms8.html` and `pms9.html`. The [source hashes](PMS_REVIEW.md#before-claiming-compliance)
identify the snapshots. Choose a new output filename for each replay.

```sh
D=docs/compatibility
python3 -B scripts/pms_audit.py --spec-dir spec --all-tracks \
    --events "$D/pms-run.jsonl" --guest-log "$D/pms-guest.txt" \
    --userpriv-log "$D/pms-userpriv.txt" \
    --observations observations.jsonl &&
go run github.com/airencracken/gentooling/cmd/pmstables \
    "$D/pms-cells.tsv" < observations.jsonl
```

Of 650 comparisons, 574 check observations, 37 concern inactive features
and 39 cover permissions the specification allows. The
[assertion index](pms-assertions.tsv) explains which test supplied each value.

## Run the suites yourself

Use a clean checkout of the tested revision for these commands. The Go
suite and [guest checks](PMS.md#check-installed-files) run separately.

```sh
go mod verify &&
make build test-worker &&
go test -count=1 -json -timeout=300s -p=3 -parallel=10 ./... > events.jsonl &&
make test-pms test-interop test-recovery
```

Five tests outside the three suites skipped in the ordinary run. The
external binhost and package cache tests passed separately against
18,770 index entries and one local archive. The unprivileged worker passed
inside the guest. The other two entries were a subprocess helper and a
retired test for a relocated rebuild function.

Use [the exporter](../../scripts/pms_evidence.py) with `events.jsonl`,
the verbose guest log and a new, empty output directory. It rejects failed
runs and missing, duplicate or skipped required cases. Review the resulting
files before sharing them.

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
