# Installed state audit

[PMS 7 §9.1](https://projects.gentoo.org/pms/7/pms.html#x1-850009.1),
[PMS 8 §9.1](https://projects.gentoo.org/pms/8/pms.html#x1-850009.1) and
[PMS 9 §9.1](https://projects.gentoo.org/pms/9/pms.html#x1-870009.1)
require installed hooks to use the package's build environment. This
covers the three STATE references in the [review queue](pms-review.tsv).

## What survives an upgrade

The [tests](../../internal/rebuild/installed_state_test.go) install version
1 in a disposable Prefix, delete its repository ebuild and eclass, then
add a setting to the current configuration. Version 2 sees that setting
when it builds. Version 1 can still call its saved eclass function and
the new setting stays absent. Each EAPI runs through a source upgrade
and a signed GPKG upgrade.

| Hook | Expected observation |
| --- | --- |
| `pkg_info` | Two calls each print `STATE_INFO installed-1`. Neither call writes files or passes its shell changes to the next call. |
| `pkg_config` | Configuration sees the value saved by `pkg_postinst`. Its changes stay local. |
| `pkg_prerm` | Removal starts with `installed-1` and sets `departing-1`. |
| `pkg_postrm` | The old package sees `departing-1`. The installed payload belongs to version 2. |

The tests invoke the optional `pkg_info` directly. Ordinary `arise info`
queries stay read-only and never execute installed hooks. A separate
test runs info and config between the two removal hooks to check that
neither consumes nor overwrites removal state.

Check the trace even if the upgrade succeeds. Arise warns on a failed
removal hook during a source upgrade. The signed binary path can roll
back the replacement. These are Arise transaction policies. The STATE
checks cover the values each hook receives.

## Package moves and binary installs

The [transition tests](../../internal/rebuild/identity_transition_test.go)
install `app-misc/probe-1.2-r3`, remove its source recipe, change the
current profile flags, and apply a repository update. Each EAPI runs a
category change, a rename, and a two-step move. Each runs once from source
and once from a signed GPKG built under a different root. The category
case uses native paths. The other two use a Prefix containing a space.

| Change | Required observation |
| --- | --- |
| Binary installation | Setup sees the target root. The Prefix stays fixed. The payload reaches the target through the installation image. |
| Category or name change | `CATEGORY`, `PN`, `P`, and `PF` reflect the final name. `PV`, `PR`, `PVR`, and an exported copy of the original identity survive. |
| Changed profile | Installed hooks still see the build-time USE selection, including the implicit architecture. |
| Unmerge | Info, config, and both removal hooks each report the expected identity once. The installed record and payload disappear. |

Previously, when the caller supplied `amd64` only through `ARCH`,
the build saw that flag but the binary and installed USE records omitted
it. The same inconsistency could select the wrong side of a conditional
`RESTRICT=test` or bind the wrong `:=` dependency. The fix applies
to new builds. Rebuild affected packages to replace old metadata.

Export the [portable inputs](https://github.com/airencracken/gentooling/blob/6319a1899a3f48387e7df5558984cf91f6e68dd4/cmd/pmscheck/README.md#package-moves-across-roots)
and run the 27 checks from the Arise checkout.

```sh
go run github.com/airencracken/gentooling/cmd/pmstransitions > transitions.jsonl
go test -count=1 ./internal/rebuild -run '^TestPMS(IdentityTransition|ArchitectureBinding|ArchitecturePolicy)$'
```

## Recovery boundary

Keep the installed database entry, including the stored ebuild and
`environment.bz2`. A saved function can run after its repository disappears.
Arise still uses the current transaction roots, execution controls, and
installed database for queries such as `has_version`.

Some legacy entries saved only part of the shell. A missing function
may require the stored recipe and its eclasses. Arise checks both removal
hooks before removing files. If their fallback needs an unavailable
repository, restore that repository before retrying. A complete Arise
snapshot defines exactly which hooks exist.

## Reproduce

Run the [lifecycle tests](../../internal/rebuild/installed_state_test.go)
from the Arise checkout with Go, Bash, and GnuPG.

```sh
go test -count=1 ./internal/rebuild -run '^Test(PMSInstalled(State|Overlay|Detached)|InstalledMixedLegacyState)$'
```

From the matching Gentooling checkout, run `go run ./cmd/pmsstate`
for portable JSON Lines inputs and expected output. See
`cmd/pmscheck/README.md` there for the replay steps. The PMS matrix records
Arise results only for these probes.

## Replay shells from Portage and pkgcore

With `ebuild`, `pebuild`, and their Python modules installed, run this
as an unprivileged user from the Arise checkout.

```sh
python3 -B scripts/compare_installed_state.py --local-group
```

The [runner](../../scripts/compare_installed_state.py) stages the first
recipe in fresh temporary roots. `--local-group` makes pkgcore use your
group for these build directories. Each producer root disappears before
[Arise takes over](../../internal/rebuild/installed_state_live_test.go).

| Shell after `src_install` | EAPI 7 | EAPI 8 | EAPI 9 |
| --- | --- | --- | --- |
| Portage 3.0.82.2 `temp/environment` | Pass | Pass | Pass |
| Portage 3.0.82.2 `build-info/environment.bz2` | Pass | Pass | Pass |
| pkgcore 0.12.47 `temp/environment` | Pass | Pass | Pass |

Arise ran `pkg_postinst`, saved and reopened a synthetic installed
record, then ran info twice, config, and both removal hooks. All nine
traces matched. Each shell also passed a separate move from
`app-misc/probe-1` to `app-test/new-probe-1`. The first post-install
hook ran from the producer shell. Info reported the same new identity
after Arise saved and reopened the record. These nine additional cases
exercise shell interoperability.

## Alternating managers

On an offline amd64 Gentoo guest, each pair used one empty tmpfs root
and a minimal profile. The first tool installed version 1. After a local
edit under `/etc` the second upgraded to 2 and the first downgraded to 1.
The other tool ran `pkg_config` after each install. In the Portage
comparison the second tool applied the move from `app-misc/handoff`
to `app-test/moved-handoff`. Arise applied it in both pkgcore directions.
Both tools configured the renamed package and the second removed it.

Each run checked both tools' installed version queries, the world entry,
VDB identity, USE, file ownership, symlink, and payload digests. All 17
hook calls had to match in order, including the saved original identity
and the new identity after the move. The edit survived all 12 runs.
See [the differences](DIFFERENCES.md#alternating-managers) for the exact
world and removal behavior. This fixture covers source transactions.
Signed binaries and interrupted writes need separate tests.

### Reading pkgcore records

pkgcore 0.12.51 omits `CATEGORY` and `PF` from both the installed shell
and the original VDB files. Arise checks the numeric `PKGMANAGER` release
marker, directory identity, and matching stored ebuild before recovering
the missing pair. A move can add the two explicit fields. If either
conflicts with the directory, stop and inspect the record. Arise creates
the archive with explicit identity and leaves the installed files alone.

The saved shell must still declare the right EAPI and removal functions.
Arise verifies the record again before invoking those functions. Each
package manager supplies its own temporary directory when replaying hooks.

### Removing a renamed package

If the saved shell names an earlier package, Arise checks that the
installed record agrees with the directory and that the recorded
repository's ordered moves lead to that exact name, version, and revision.
Arise checks again before opening the shell. Preview never executes it.
An unchanged name needs no move history. If a move cannot be verified,
restore the matching repository's `profiles/updates` and retry
`arise --pretend unmerge category/package`. Preserve the saved environment.

### Replay either comparison

Build the static executable and export the trusted fixtures from this checkout.

```sh
make static
go run github.com/airencracken/gentooling/cmd/pmshandoff > handoff.jsonl
```

Use a disposable offline Gentoo VM with Portage 3.0.82.2, `egencache`,
`portageq`, and Python. For each row from 0 through 5, start with a fresh
tmpfs root containing the guest's tools, libraries, system accounts,
`/dev`, `/sys`, and `/proc`. Leave `/etc/portage`, `/var/db`, `/var/cache`,
`/var/lib/portage`, `/opt`, and `/var/tmp` empty. Give `/tmp` and
`/var/tmp` mode 1777 and `/var/log` mode 2775 and owner `root:portage`.

Copy `arise`, `handoff.jsonl` and the [runner](../../scripts/manager_handoff.py)
to the guest's `/tmp`. As root there, run `python3 -B manager_handoff.py 0`
with the appropriate row number. The runner disables package sandbox
features inside the VM. Never run a transaction on the host.
Combine the console logs and run
`python3 scripts/manager_handoff.py --collect < guest.log` to check for
missing or duplicate runs and emit [the JSON results](manager-handoff.json).

For the second comparison, install pkgcore 0.12.51 in the disposable guest
and generate `handoff.jsonl` with
`go run github.com/airencracken/gentooling/cmd/pmshandoff -pkgcore`.
Run all six rows again, each in a fresh root. Collect the separate logs
with `python3 scripts/manager_handoff.py --collect-pkgcore < guest.log`.
The [pkgcore results](pkgcore-handoff.json) include the individual
`pconfig` statuses. The test also queries the VDB with `pquery`.
