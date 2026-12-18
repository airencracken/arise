# Coordinated USE changes and recovery across reboots

## Replaying blocked installs

These December 14 development tests repeated the [three blocked installs](https://github.com/airencracken/arise/blob/a12aca0fb283224fdefaf54555299e78e5b8f25f/docs/archive/audits/TREE_FOLLOWUP_2026-12-12.md#three-blocked-installs)
on the same host. Each original request used an exact version, exited 1
and reported an incomplete plan. Arise left the host policy unchanged.

| Exact target and proposal | package.use entries | Install actions |
| --- | ---: | ---: |
| sys-cluster/ceph-20.1.1-r1, previous master, Python 3.12 | 90 | 129 |
| sys-cluster/ceph-20.1.1-r1, Python 3.13 | 87 | 124 |
| sys-cluster/ceph-20.1.1-r1, Python 3.13 with `-mgr` | 61 | 96 |
| app-office/libreoffice-25.2.7.2-r1 | 3 | 85 |
| dev-python/pyside-6.11.3 | 0 | 27 |

Each row passed a separate CLI replay. We copied the host Portage
configuration into a private directory for each proposal, pointed
`make.profile` at the original profile and wrote just that proposal's
additional lines to a final `package.use` fragment. For example, the
Ceph commands were

```sh
arise --json --pretend install '=sys-cluster/ceph-20.1.1-r1'
arise --json --portage-config-root "$copy" --pretend --update --complete-graph install '=sys-cluster/ceph-20.1.1-r1'
```

Every replay exited 0 with a complete, verified plan, the advertised
action count and no removals or conflicts. These were planning tests.
We did not build these packages or test the resulting applications.

**Both new Ceph previews would downgrade dev-libs/libfmt in slot 0
from 12.1.0 to 11.1.4.** This Ceph recipe requires
`<dev-libs/libfmt-11.1.5:=`. Check retained consumers before proceeding.
The smaller option also disables the Ceph manager. It appears separately
so an administrator can reject that tradeoff.

## How the search changed

For a single initial REQUIRED_USE conflict, Arise compares up to four
one-flag fixes. When multiple flags must change together it tries one
minimal combination. It favors fewer same-slot downgrades, then fewer
package entries, flag changes and actions. Each policy has at most four
rounds to collect edits and three additional attempts to remove groups of
edits. A single requested package with no explicit USE constraints can
also get a second preview that disables a feature implicated in multiple
conflicts. Arise checks the resulting plans independently.

The first Python 3.13 proposal had 90 entries and 128 actions. Removing
one line at a time identified three candidates. Replaying without all
three selected python-dateutil 2.9.0_p0 and scikit-learn 1.8.0 for new
installs. This avoided changes to tzdata, narwhals and uv-build.
In 87 fresh checks, dropping any one remaining line left a conflict.
For that last sweep a test build skipped generating follow-up advice
after the original resolve. The successful full-policy replays used the
ordinary CLI. The sweep cannot rule out another combination of edits.

The wider search cost **3.30 seconds more** on this blocked Ceph
request. We timed the full JSON command above, with one warmup per build
and three pairs in alternating order. Previous master (`7a9e4e1`) took
1.043, 1.042 and 1.028 seconds, median **1.042**. The development build
took 4.343, 4.388 and 4.339 seconds, median **4.343**. Each build returned
the same conflict details on each run. This measures generating advice
after failure. It says nothing about throughput on successful installs.

## Reboot and rollback

A network-isolated Firecracker 1.17.0 guest used KVM, four vCPUs, 4 GiB
RAM, Linux 7.3.0-gentoo and a private ext4 disk. The static test binary
included the recovery implementation from `9c0018e` and an early version
of the resolver changes. Its SHA-256 was
`c616281b21fed2c3a8d23b73a03bdbaca53ef8827af55c9402bc978f667c37b7`.

1. Install version 1 of four local EAPI 8 packages, alpha, bravo,
   charlie and delta. Each owns a file under `/opt/shared`. Save the
   world file and write a test value to PostgreSQL 18 and Redis over
   Unix sockets.
2. Start `arise --jobs=1 --update --complete-graph install @world`.
   Send SIGTERM after alpha commits. Arise exits 130, one item is
   complete and three remain. Boot the same disk and check the mixed
   package state and both service values.
3. Run `arise --verbose --resume`. All four packages reach version 2.
   The resumed set links all three remaining archives to their original
   inodes. Its signed manifest refreshes six directory records.
4. Preview both restores. Each reports a repository fingerprint scope
   mismatch between selected source files and repository identity.
   Stop, compare SHA-256 for all 14 fixture repository files and review
   both drift reports. The files match. Approve each reviewed digest
   separately. This step required operator review.
5. Restore the resumed set. Only alpha remains at version 2. The times
   on `/opt` and `/opt/shared` match the signed values to the nanosecond.
   Restore the original set to return all four packages to version 1.
   Both same-boot verification attempts fail as expected.
6. Boot again. Both `recover verify-set` checks pass. All 15 journals
   are committed. `doctor vdb` and `doctor deps` are clean. The world file
   matches byte for byte, each fixture file has its original content and
   both services return the original value, 7319.

This focused guest exercised a controlled interruption. It did not
simulate power loss or change service binaries. The earlier
[95-action workload](STABILIZATION_0.0.67.md) and the
[73-archive disposable-root test](RESUME_REUSE_2026-12-14.md) are
separate experiments.
