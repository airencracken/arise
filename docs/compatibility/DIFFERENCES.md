# Where the tools disagree

Compare Arise, Portage, and pkgcore on shared fixtures and local checks. Each row
shows a reproducible difference. **Open** means the interpretation is still
under review. Agreement between two tools alone cannot settle a PMS question.

## World updates across repository snapshots

The [snapshot rehearsal](../testing/RESCUE_LAB.md#upgrading-across-gentoo-snapshots)
builds `sys-apps/pv` from the 8 September 2026 Gentoo tree, upgrades it
from the 30 December tree, and reboots before comparing `-puDN @world`.
The counts below compare package versions selected for installation.
They exclude ordering and USE differences. Neither tool applied the world
plan. These are update policy differences outside the PMS.

| amd64 stage | Arise | emerge | Only in emerge |
| --- | ---: | ---: | --- |
| 6 September, OpenRC, merged-usr | 144 | 144 | None |
| 31 December, OpenRC, split-usr | 9 | 11 | Two downgrades |
| 31 December, systemd, merged-usr | 9 | 11 | Two downgrades |

**Resolved.** Arise used to skip install-time tools when keeping the
parent package. That missed one upgrade in the September world plan and
two with `-puDN app-crypt/pinentry`. Arise and Portage 3.0.81.3 now
select the same 130 package versions for that narrower request.

- The installed `app-crypt/pinentry-1.3.3` recorded an `IDEPEND` on
  `>=app-eselect/eselect-pinentry-0.7.4`. The deep update selects 0.7.5.
- The December recipe for `acct-group/root-0-r2` adds
  `!prefix? ( >=sys-apps/shadow-4.6 )`. The September record lacks this
  field. Portage's debug trace shows several retained accounts requesting
  `shadow`. With dynamic dependencies disabled, Portage drops only
  `sys-apps/shadow-4.20.5` from the pinentry preview.

To isolate the second case, compare `arise -puDN acct-group/root` with
`arise -puDN --dynamic-deps=false acct-group/root` on the September
guest. The first reaches the new tools and the second has no work.
`arise sets @changed-deps` should include the account itself. A normal
deep update can update its installer without reinstalling the account.

Native `-uD` follows active install tools even with `--with-bdeps=n`.
It can select a missing tool. Retaining a package does not require
install-time tools for runtime verification or trigger installation
into a separate build root.

Both December stages were **newer than the last repository snapshot**.
Portage 3.0.83 proposed moving `sys-apps/portage` from 3.0.83-r3 to
3.0.83-r2 and `sys-auth/pambase` from 20260730-r1 to 20251104-r1. Arise
kept the installed versions. Check the tree date and your accepted keywords
before acting on a downgrade.

**Open.** Two optional settings still give different results on the
September guest for `-puDN app-crypt/pinentry`.

| Setting | Arise | Portage 3.0.81.3 |
| --- | --- | --- |
| `--with-bdeps=n` | 127 versions | Same versions plus `app-text/sgml-common-0.6.3-r8` |
| Recorded dependencies (`--dynamic-deps=false` in Arise, `--dynamic-deps=n` in emerge) | Hits the backtrack limit revising Perl 5.44.0 to 5.42.2 | 129 versions |

The Perl conflict also occurred before the installer fix. Raising the
limit to 100 still failed on an alternative in `virtual/perl-Encode`.

## Installed dependency changes

On a workstation with 1,307 installed slots, Portage 3.0.83 returned an
empty `@changed-deps`. Arise returned 396 exact versions. For example,
the installed `acct-user/cron-0-r3` required only `acct-group/cron`.
Its indexed recipe also required `acct-user/root`.

Portage’s `strip_slots` updates its input in place. Its set implementation
compared the return values, which were both `None`. The
[live set check](../../scripts/test_live_sets.py) evaluates RDEPEND,
IDEPEND, and PDEPEND with Portage’s own USE and slot helpers and compares
the resulting lists. Of the 396 matches, 344 had runtime or post-install changes and
52 had only install-time changes. A match points to a changed recipe. Check
the impact before deciding to rebuild. This test covers the named
set. The resolver option `--changed-deps` has a separate code path. Run
`make test-live-sets` on a Gentoo host to check the local result. This
difference concerns package manager behavior outside the PMS.

### Does the resolver flag behave the same way?

We changed one dependency class per package in a disposable root. Three
controls covered unchanged metadata, an inactive USE condition, and a saved
slot binding. Every package stayed at version 1.

| Pretend request | Arise | Portage 3.0.83-r2 | pkgcore 0.12.51 |
| --- | --- | --- | --- |
| `@changed-deps` | 3 direct matches | Empty set | Unknown set |
| `-puD --changed-deps --with-bdeps=n @world` | 3 rebuilds | Same 3 | Unknown flag |
| `-puD --changed-deps --with-bdeps=y @world` | 5 rebuilds | Same 5 | Unknown flag |

Both resolvers picked up the RDEPEND, IDEPEND, and PDEPEND changes. Enabling
build dependencies added the DEPEND and BDEPEND changes. Neither selected
a control. The ordinary deep update scheduled no work in either tool.
We also ran the four pretend requests with the Portage 3.0.84 sources
and [revision a5ae61645](https://github.com/gentoo/portage/commit/a5ae616454b8a7d93817969ead6c3e0b3ba9b390).
Both returned the same results as 3.0.83-r2.

As a separate control, we evaluated the same eight pairs of expressions
with pkgcore’s `DepSet` library. Our script removed recorded slot bindings
and compared the active atoms. It detected all five changes and left the
three controls alone. The script supplies the comparison policy. There
is no equivalent built-in pmerge result on the tested configuration.

Run `make compare-changed-deps` with emerge and pmerge installed. The
[comparison](../../scripts/compare_changed_deps.py) checks Arise against
the expected package names and prints the other tools’ results so a future
change in behavior is visible.

## USE choices

Across 2,376 synthetic selections, Portage differed from Arise on 96
and pkgcore on 300. All 96 Portage differences also occurred with
pkgcore. The 15 rows in the matrix show one small example per expression
and outcome. The [USE audit](PMS_USE.md) explains each match count.

With only `c` enabled, all three accept `^^ ( a? ( b ) c )`. Add an
explicit all-of group around the conditional and Arise counts two
matches. Both other managers still accept the expression. With no flags
enabled, `?? ( a? ( b ) c )` permits zero matches. Only pkgcore rejects it.

We checked all 15 examples and five controls in each edition using
`emerge` and `pmerge` in temporary roots. All 120 pretend decisions agreed
with the respective libraries. These inputs deliberately exercise edge
cases. The counts say nothing about their frequency in the tree.

## USE dependencies

What happens when `cat/pkg` has no `x` flag? All eight differences in
the [378 cases](pms-use-deps.jsonl) involve that situation. Each repeats
in EAPIs 7, 8, and 9. Choose **USE dependencies** in the matrix above
to see the individual inputs.

| Requirement | Caller | Arise | Portage | pkgcore |
| --- | --- | --- | --- | --- |
| `[x?]` | x disabled | Match | Miss | Match |
| `[!x?]` | x enabled | Match | Miss | Match |
| `[-x]` | Either | Miss | Miss | Match |
| `[x=]`, `[!x?]` or `[x?,!x?]` | x disabled | Miss | Miss | Match |
| `[!x=]` | x enabled | Miss | Miss | Match |

Arise applies a conditional requirement only when its guard is true.
Portage checks for the flag even when the guard is false. When a
requirement applies, Arise requires the flag to be declared unless the
dependency supplies a default. In the six disabled-flag examples,
pkgcore treats absence as disabled. These are our interpretations of
PMS 7 section 8.2.6.4 and PMS 8–9 section 8.3.4.

If a missing flag should count as disabled, write `cat/pkg[-x(-)]`.
All three matchers agree on every explicit-default case tested.

[Download the recorded observations](pms-use-dep-results.json) for
Portage 3.0.82.2 and pkgcore 0.12.47. We also ran `emerge` and `pmerge`
in pretend mode in temporary roots for the eight differences and two
controls per EAPI. All 60 decisions matched their respective libraries.

```sh
go run github.com/airencracken/gentooling/cmd/pmsusedeps > use-deps.jsonl &&
    cmp use-deps.jsonl docs/compatibility/pms-use-deps.jsonl
go test -count=1 ./internal/resolve ./internal/planvalidate -run '^TestPMSUseDependencyCorpus$'
python3 -B scripts/compare_use_dependencies.py --commands > use-dep-results.json
```

## EAPI headers

The three readers agreed on 42 of 72 source prefixes. The table
shows the other 30. These results cover header extraction only.

- On 24 malformed assignments or invalid names, pkgcore reported a
  metadata error. Arise and Portage returned 0 for a malformed line
  or kept the literal `+7`, `+8`, or `+9`. Section 7.3.1 permits a leading
  plus in the capture. The separate name rule in chapter 3 forbids
  it. Arise cannot run those identifiers.
- On six inputs Portage and pkgcore read the edition number while
  Arise returned 0. Arise reads physical lines terminated by LF and
  skips spaces and tabs. Bash kept the carriage return in `EAPI=9\r\n`
  and tried to run a vertical tab on its own line. Arise keeps the
  strict interpretation for these malformed inputs.

The [EAPI audit](PMS_EAPI.md) covers the separate checks at worker
startup, after sourcing, and during an index refresh.

## Repository versions

Arise, Portage 3.0.82.2, and pkgcore 0.12.47 listed versions of `cat/pkg`
in 11 temporary layouts per edition. They agreed on 24 of 33 inputs.
These three differences repeated in EAPIs 7, 8, and 9. The columns show
version strings from direct lookup before dependency resolution.

| Layout under `cat/` | Arise | Portage | pkgcore |
| --- | --- | --- | --- |
| Valid `pkg/pkg-1.ebuild` beside `.hidden` pointing to itself | 1 | 1 | None, link error |
| `pkg/pkg-1.ebuild` is a directory | None | 1 | None |
| `pkg/pkg-1.ebuild` points to a missing file and `pkg/pkg-2.ebuild` traverses a regular file | None | 1, 2 | None |

**Interpretation.** PMS §4.2 requires ignoring hidden entries. The loop
should leave version 1 visible. Under §4.3, a directory or broken link
supplies no ebuild file. Arise keeps the valid sibling and rejects both
kinds of false matches. These are differences in the other readers.
They do not establish what a package manager will install.

In disposable EAPI 9 roots, `pquery --raw` also reported the hidden
link loop and returned no versions. `emerge --pretend --nodeps` hit
`IsADirectoryError` and `NotADirectoryError` on the other two layouts.
See the [repository audit](PMS_TREE.md) and
[comparison fixture](../../internal/walker/tree_compare_live_test.go).

## Runtime blockers

We ran `-p -u -D cat/app` in disposable roots with `cat/lib-1:0` installed
and empty world and system sets. Each tool gave the same answers across
EAPIs 7, 8, and 9. The 90 previews cover ten RDEPEND scenarios per edition.
These are solver decisions. They do not show the order of real package hooks.

| Blocker or choice | Arise | Portage 3.0.82.2 | pkgcore 0.12.47 |
| --- | --- | --- | --- |
| Weak self-block `!cat/app` | Keep | Keep | Reject |
| Strong self-block `!!cat/app` | Reject | Reject | Reject |
| Other slot `!!cat/lib:1` | Keep | Keep | Keep |
| `!<cat/lib-2` or `!!<cat/lib-2` with a successor | Upgrade | Remove | Reject |
| Strong version block or an unavailable alternative | Upgrade | Remove | Reject |
| Strong version block or `=cat/lib-1` | Keep | Remove | Keep |
| `!!<cat/lib-2` with only a newer parallel slot | Remove | Remove | Reject |
| `!cat/lib` or `!!cat/lib` | Remove | Remove | Reject |

**Keep**, **upgrade**, and **remove** describe the installed library.
**Reject** means the solver reported a blocker conflict. The successor is
`cat/lib-2:0`. The two direct upgrade cases and the missing alternative
also offer `cat/lib-3:1`. Installing that parallel slot alone would leave
the blocked version in place.

The [weak self-block exception](PMS_BLOCK.md) lets the declaring version
coexist with itself. For the two choices, Arise preserves a usable library
by taking the upgrade when necessary or retaining the installed match.
The PMS does not prescribe one preferred solution.

## Recursive make

A successful build can hide a broken test target. In these examples,
the top-level Makefile has a target whose recipe runs
`$(MAKE) -f /dev/null` with the same target name. GNU make executes
that recursive command even during a dry run. A missing target in the
child makes the parent recipe fail.

| Makefile | Arise | Portage 3.0.82.2 | pkgcore 0.12.47 |
| --- | --- | --- | --- |
| Both targets work | Run check | Run check | Run check |
| Only test exists | Run test | Run test | Run test |
| Recursive check fails, test works | Abort | Run test | Run test |
| Recursive test fails, no check | Abort | Skip | Skip |

The results repeated in EAPIs 7, 8, and 9. Arise previously continued
in both failure cases. We interpret
[PMS §9.1.8](https://projects.gentoo.org/pms/9/pms.html#srctest) to
require stopping when the selected target exists and fails. Look for
the outer make error after the child’s missing-target message.

[Download the Makefiles and results](pms-test-targets.json). The
[Arise test](../../internal/phaseproto/pms_phase_defaults_test.go)
checks the implicit default, exit status, and file written by the target.
The [comparison runner](../../scripts/compare_test_targets.py) marks
entry and return around `default` in `ebuild` and `pebuild` and records
the executed target. Run it as a normal user. We used `--local-group`
to give the isolated pkgcore process the caller’s group.

```sh
python3 -B scripts/compare_test_targets.py --local-group > targets.json &&
    cmp targets.json docs/compatibility/pms-test-targets.json
```

## Source phase directories

If an ebuild defines `src_test` and `S` is missing, **stop before
running the test**. For a package that intentionally builds directly
in `WORKDIR`, set `S="${WORKDIR}"` in the ebuild. Otherwise check the
unpacked directory name.

The published [PMS 7 §9.1.8](https://projects.gentoo.org/pms/7/pms.html#x1-930009.1.8)
appears to allow an unconditional fallback. Gentoo
[corrected both sections in 2019](https://github.com/gentoo/pms/commit/0038f90a942f0856ae2533b26f709002a3ec80ae)
retroactively for EAPI 4 and later. Apply the
[§9.1.1 conditions](https://projects.gentoo.org/pms/7/pms.html#x1-860009.1.1)
to `src_test` and count a defined test phase when checking `src_install`.

The [probes](../../internal/phaseproto/working_directory_test.go) produced
the same outcomes in EAPIs 7, 8, and 9. Each row isolates phase entry.
Unless specified, `S` is absent, `A` is empty, and there are no other
source phase definitions. **Reject** means a directory error before the
phase body runs.

| Phase and condition | Arise | Portage 3.0.82.2 | pkgcore 0.12.47 |
| --- | --- | --- | --- |
| Test with an existing source directory, default or custom | S | S | S |
| Default test, absent S or a regular file | WORKDIR | WORKDIR | WORKDIR |
| Default test, only install defined | WORKDIR | WORKDIR | WORKDIR |
| Default test, nonempty A | Reject | Reject | Reject |
| Default test, unpack, prepare, configure, or compile defined separately | Reject | Reject | Reject |
| Test defined directly or exported by an eclass | Reject | Reject | WORKDIR |
| Default install, test defined | Reject | Reject | Reject |

Portage matched all 39 outcomes. The six pkgcore differences were the
direct and inherited tests in each EAPI. `pebuild` also returned zero
for all 18 directory errors. The [runner](../../scripts/compare_working_directories.py)
checks the actual directory printed by the hook or Makefile and requires
an explicit diagnostic for rejection. It runs unprivileged with automatic
prerequisite phases disabled. Gentooling exports the fixtures with
`go run ./cmd/pmscwd`.

## Command exit status

The [three recipes](pms-command-status.jsonl) write the results of
`nonfatal` and pipeline checks into the staged image. A successful build
can hide an incorrect return value. Compare the [recorded files](pms-command-results.json)
from Arise, Portage 3.0.82.2, and pkgcore 0.12.47.

| Probe | EAPI | Arise | Portage | pkgcore |
| --- | --- | --- | --- | --- |
| External `nonfatal` runs a child that exits 42 | 7–9 | 42 | 42 | 0 |
| Wrapped function checks a failed pipeline with `assert -n` | 7–8 | Caught | Missed | Caught |
| Direct `nonfatal assert -n` after a failed pipeline | 7–8 | Caught | Caught | Caught |
| Direct `nonfatal assert -n` after a clean pipeline | 7–8 | Success | Failure | Success |

The child prints a marker before exiting. All three managers recorded it,
preserved status 37 for a shell function, and ran `nonfatal` through `xargs`.
In EAPI 9, `assert` is banned. All three printed `6 0 19 0` with
`pipestatus -v` and returned the last failure, 19. A clean pipeline returned 0.

PMS 12.3.1 specifies status preservation. The direct assertion probe also
tests whether a wrapper preserves the preceding pipeline for the assertion
in section 12.3.6. The nested probe creates the pipeline inside the wrapped
function, removing that ambiguity.

Run unprivileged with `ebuild` and `pebuild`. The recorded run used the
caller’s group for pkgcore’s temporary build directories.

```sh
go run github.com/airencracken/gentooling/cmd/pmscommandstatus > commands.jsonl &&
    cmp commands.jsonl docs/compatibility/pms-command-status.jsonl
python3 -B scripts/compare_command_status.py --local-group > results.json &&
    cmp results.json docs/compatibility/pms-command-results.json
```

## Saved profile variables

Does `USE_EXPAND` list the profile’s `PROFILE_PROBE` group inside
`src_install`? The [three recipes](pms-saved-profiles.jsonl) record the
answer in the staged image. All three managers provided the ordinary
profile setting used as a control.

| EAPI | Arise | Portage 3.0.82.2 | pkgcore 0.12.47 |
| --- | --- | --- | --- |
| 7 and 8 | Exported | Exported | Not listed |
| 9 | Shell only | Shell only | Not listed |

**Exported** means the shell lists the group and a child can read
`USE_EXPAND`. **Shell only** means only the shell has the list.
**Not listed** means the group was absent from the shell’s list.
This comparison uses the ebuild’s export rules in PMS section 11.1.

The [runner](../../scripts/compare_saved_profiles.py) also looked for
a literal `USE_EXPAND` declaration in the two tools’ temporary saved
shells and Portage’s `build-info/environment.bz2`. None contained one.
The ordinary variable declaration appeared in every file. These file
checks cannot tell us what either manager restores at removal time.
[Arise’s removal tests](PMS_ENV.md#changing-profiles) run the hooks.

Run the comparison unprivileged with `ebuild` and `pebuild` available.
The [recorded results](pms-saved-profile-results.json) use the caller’s
group for pkgcore’s temporary build directories.

```sh
python3 -B scripts/compare_saved_profiles.py --local-group > saved-profiles.json &&
    cmp saved-profiles.json docs/compatibility/pms-saved-profile-results.json
```

## Phase environments

The 24 [environment probes](PMS_ENV.md) ran through Arise in both batch
and split mode, Portage 3.0.82.2 `ebuild`, and pkgcore 0.12.47 `pebuild`.
Arise completed all 24 in each mode, Portage completed 20, and pkgcore 14.
The table shows the first failed assertion per fixture. A dash means
that the fixture passed.

| Probe | EAPI | Portage | pkgcore |
| --- | --- | --- | --- |
| Profile controls | 7, 8, 9 | `CONFIG_PROTECT` missing | `CONFIG_PROTECT` missing |
| Forbidden inputs | 7, 8, 9 | — | `GZIP` still set at setup |
| Package and phase identity | 7, 8 | — | Child lacked the expected `EBUILD_PHASE` |
| Package and phase identity | 9 | — | Child received `CATEGORY` |
| Nested inheritance | 9 | `ECLASS` marked for export | — |
| External install helper | 9 | — | Child received `ED` |

All ten failing `pebuild` runs returned zero. The comparison checks phase
markers and the final success marker as well as the exit code. It ran
unprivileged with the caller’s group for temporary build directories.
For pkgcore this required a process-local override of `portage_gid`.
The results describe these versions and fixtures only.

### Variable visibility

A second run checks every required variable at setup, unpack, prepare,
configure, compile, and install, including the two inaccessible destination
variables. Each tool had 437 observations. Arise passed the native worker
cases. The table lists differences from the [phase variable matrix](PMS_ENV.md#phase-variable-matrix)
for Portage 3.0.82.2 and pkgcore 0.12.47.

| EAPI | Phase | Portage `ebuild` | pkgcore `pebuild` |
| --- | --- | --- | --- |
| 7 and 8 | All six | — | Child lacked `EBUILD_PHASE` and `EBUILD_PHASE_FUNC` |
| 9 | All six | — | Child received `PF`, `CATEGORY`, and `T` |
| 9 | All five source phases | Child received `S` | Child received `WORKDIR`, `S`, `D`, and `ED` |
| 9 | Configure and compile | Child also received `D` | Included above |

Rows overlap in EAPI 9. Counting each variable once per phase gives
7 differences for Portage and 62 for pkgcore. Both commands exited
successfully in every run. The [results](phase-variables.json) compare
visibility and whether exported values match their shell values.
Paths can differ between tools. These commands stop at the image and
do not test the installed package hooks.

## Alternating managers

In [12 shared-root runs](PMS_STATE.md#alternating-managers), Arise traded
places with each peer on EAPIs 7, 8, and 9. Every run preserved the local
edit. Each column describes the tool performing the operation.

| Observation | Arise | Portage 3.0.82.2 | pkgcore 0.12.51 |
| --- | --- | --- | --- |
| Protected update path in `CONTENTS` | Pending `._cfg` file | Intended filename | Intended filename |
| Separate `CATEGORY` and `PF` files on install | Present | Present | Absent |
| `REPLACING_VERSIONS` on first install in `pkg_preinst` and `pkg_postinst` | Empty | Empty | Unset |
| `REPLACED_BY_VERSION` on standalone removal | Empty | Unset | Unset |
| Selected package after unmerge | Still in world | Removed | Removed |

A separate [Gentoo Prefix handoff](../../COMPATIBILITY.md#test-a-prefix-upgrade)
reproduced the unset variable with Portage 3.0.83 on EAPI 9. Both
`pkg_prerm` and `pkg_postrm` ran. The package’s files and database entry
were gone after unmerge.

All 15 `pconfig package` invocations ran the expected configuration hook
and returned 1. The guest's `package_func` returns 1 after its match loop.
The runner records that exit status and separately checks the hook trace.
Arise applied both the package and world moves in the pkgcore runs.

Compare the pending file before treating a digest difference as damage.
To stop selecting a removed package in Arise, use `arise deselect category/package`.
World selection and pending filenames are tool policies. For hook values
see the [phase variable audit](PMS_ENV.md#phase-variable-matrix).

Download the [Portage results](manager-handoff.json) or [pkgcore results](pkgcore-handoff.json) as JSON.

## Profile policy

The three tools agreed on package visibility and system membership
in 67 disposable profiles. Portage 3.0.82.2 differed from Arise on the
enabled flags in 19 cases. pkgcore 0.12.47 differed in those same cases
and 15 more. Both `emerge` and `pmerge` reproduced their libraries’ flags.

### Whole-line removal

Arise applies [PMS §5.2.5](https://projects.gentoo.org/pms/9/pms.html#simple-linebased-files)
to the complete line before parsing the package atom. Both comparison
tools reported `-cat/pkg` as an invalid atom and kept the earlier rule.
This is an interpretation difference worth checking when sharing profiles.

| File | Parent | Child | Arise | Portage and pkgcore |
| --- | --- | --- | --- | --- |
| `package.use` | `cat/pkg global` twice | `-cat/pkg global` | global off | global on |
| `package.use` | `cat/pkg -ordinary` | `-cat/pkg -ordinary` | ordinary on | ordinary off |
| `package.use.mask` or `package.use.stable.mask` | `cat/pkg base` | `-cat/pkg base` | base on | base off |
| `package.use.force` or `package.use.stable.force` | `cat/pkg global` | `-cat/pkg global` | global off | global on |
| `package.use.stable` (9 only) | `cat/pkg global` | `-cat/pkg global` | global off | global on |

Those six differences per edition plus one in EAPI 9 account for 19 of
the 22 new inputs. All tools agreed on the final flags when the child
added the same rule back in a later line. [Download the inputs](pms-profile-inputs.jsonl)
to see the complete defaults and other rules.

### Stable keyword decisions

In the original 45 profiles, Portage agreed with Arise. pkgcore differed
in the following five cases per EAPI.

Each row starts with `ACCEPT_KEYWORDS="amd64"`. The extra acceptance
rule applies to this package only. “Stable” means the resulting flags
include the stable-only profile settings.

| KEYWORDS | Extra acceptance | Arise and Portage | pkgcore |
| --- | --- | --- | --- |
| `amd64` | `~amd64` | Testing | Stable |
| `amd64 ~arm64` | `~arm64` | Testing | Stable |
| `arm64` | `arm64` | Stable | Testing |
| `amd64` | `~*` | Testing | Stable |
| `amd64` | `**` | Testing | Stable |

The stable result enables `global` and `parent` and masks `order`.
On EAPI 9 it also enables `leaf` and disables `drop` and `stable`.
Read the [profile policy audit](PMS_PROFILE.md) for the visibility test.
These are synthetic inputs. Nine unsupported EAPI cases are excluded.
The [live profile comparison](PMS.md#compare-profile-decisions) measures
a separate effect. On the split-usr desktop, all 108 differences in
`REQUIRED_USE` results disappeared with identical USE settings.

## Profile substitutions

Read `OBSERVED="$USE"` in the child after its assignment. The
results below hold for EAPIs 7, 8, and 9. Tokens are sorted for comparison.

| Parent USE | Child USE | Arise | Portage 3.0.82.2 | pkgcore 0.12.47 |
| --- | --- | --- | --- | --- |
| `one` | `${USE} xattr` | `one xattr` | `xattr` | `one xattr` |
| `-* one two` | `three` | `one three two` | `three` | `three` |

The [profile audit](PMS_STACK.md) explains how explicit references now
carry the inherited list once. Of 114 examples per edition, seven agreed
across all three readers. Arise differed from Portage on 107 and from
pkgcore on 106. These are substitutions before package policy. The
readers can still agree on the final enabled flags.

The downloadable comparison preserves repeated tokens and ordinary
string spacing. Each input assignment occupies one layer.

## Library destinations

Arise, Portage 3.0.82.2-r1, and pkgcore 0.12.47 agreed on 21 of 27
library destinations. The same two inputs differed on EAPIs 7, 8, and 9.
Here all paths are relative to the staging image.

| Environment | Arise | Portage | pkgcore |
| --- | --- | --- | --- |
| `ABI=x LIBDIR_x=libx` | `/opt/test/libx` | `/opt/test/libx` | `/opt/test/libx` |
| `ABI= LIBDIR_=libempty` | `/opt/test/libempty` | `/opt/test/lib` | `/opt/test/lib` |
| `ABI=x LIBDIR_x=` | `/opt/test` | `/opt/test/lib` | `/opt/test/lib` |

[Algorithm 12.4](https://projects.gentoo.org/pms/9/pms.html#x1-137035x4)
tests whether a variable is set. An empty ABI selects `LIBDIR_`. An
explicitly empty mapping gives the destination itself. If this surprises
you, unset the variable to use the default. The
[upstream correction](https://github.com/gentoo/pms/commit/544d28de1b799ffe839bd6d7b5bc15b4d8e5970d)
removed historical `CONF_LIBDIR`, `CONF_LIBDIR_OVERRIDE`, and `DEFAULT_ABI`
handling for these helpers. [Section 2.2](https://projects.gentoo.org/pms/9/pms.html#defined-eapis)
applies this rule to earlier EAPIs as well.

[Download all inputs and results](library-destinations.tsv). A dot means
the destination itself. Arise checks `get_libdir` and installed files for
all four `dolib` and `newlib` variants. The reference probe checks the
file installed by Portage’s `dolib.a` and the destination pkgcore’s helper
would send to its daemon. It does not run a pkgcore merge.

```sh
go test -count=1 ./internal/phaseproto -run '^TestPMSLibraryDestination$'
python3 -B scripts/compare_library_helpers.py /usr/lib/portage/python3.14 /usr/lib/pkgcore/ebd
```

## Interactive source packages

All three tools selected the requested version in all 12 pretend cases.
Arise and emerge marked all six active cases with `I`. pmerge selected the
same packages without a marker. The table groups identical results for
EAPIs 7, 8, and 9. Only Arise was tested beyond the pretend plan.

| PROPERTIES | USE | Arise plan | emerge plan | pmerge plan | Arise preflight |
| --- | --- | --- | --- | --- | --- |
| Empty | `-cdinstall` | Selected | Selected | Selected | Passed |
| `cdinstall? ( interactive )` | `-cdinstall` | Selected | Selected | Selected | Passed |
| `cdinstall? ( interactive )` | `cdinstall` | Selected, I | Selected, I | Selected | Passed |
| `interactive` | `-cdinstall` | Selected, I | Selected, I | Selected | Passed |

### What the I means

The package declares that it may need a terminal under
[PMS §7.3.5](https://projects.gentoo.org/pms/9/pms.html#properties).
Only [`pkg_config`](https://projects.gentoo.org/pms/9/pms.html#pkgconfig)
may prompt. Run `arise --pretend config cat/pkg` to preview a trusted
installed hook, then `arise config cat/pkg` to run it.

For a package using Gentoo’s `cdrom.eclass`, make the media available
**before** starting the build. For example, add `games-rpg/comi discs` to
`/etc/portage/package.env` and put the mounted directories in
`/etc/portage/env/discs`.

```sh
CD_ROOT_1="/mnt/disc1"
CD_ROOT_2="/mnt/disc2"
```

The [two-disc test](../../internal/rebuild/live_cdrom_test.go) uses
the real eclass and two temporary directories containing test files.
It verifies the merged contents. An unpack function that requires a
reply from standard input gets EOF. The [failure test](../../internal/rebuild/interactive_test.go)
checks that a failed unpack leaves no installed file or package record.

[Download the plans](interactive-plans.tsv). A dash indicates no `I`
marker. Run these commands from the checkout with emerge, pmerge, and
a trusted Gentoo repository installed.

```sh
make static
python3 -B scripts/compare_interactive.py ./arise > plans.tsv
diff -u docs/compatibility/interactive-plans.tsv plans.tsv
go test -count=1 -v ./internal/rebuild -run '^TestInteractive'
go test -tags=live_portage -count=1 -v ./internal/rebuild -run '^TestLiveInteractiveCDROM$'
```

## Reproduce a result

Run the comparisons from the Arise checkout with Portage and pkgcore
installed for Python 3.14.

```sh
python3 -B scripts/compare_eapi_headers.py > header-results.json
make compare-tree
make compare-use-choices
python3 -B scripts/compare_use_commands.py > use-commands.jsonl
make compare-version-operators
python3 -B scripts/compare_profile_stacking.py > profile-results.json
python3 -I -B scripts/compare_profile_policy.py > policy-results.json
make static
python3 -B scripts/compare_blockers.py ./arise > blocker-results.jsonl
python3 -B scripts/compare_working_directories.py --local-group > cwd-results.json
python3 -I -B scripts/compare_phase_environment.py --local-group > environment-results.json
python3 -B scripts/compare_phase_variables.py --local-group > variable-results.json
```

- **USE choices** declare `a b c d e`. Only the listed flags are enabled.
  Each example uses the fewest enabled flags that produced those three
  answers for the expression. See [nested choices](PMS.md#nested-choices)
  and the [fixture](../../internal/planadapter/use_choices_test.go).
- **Version matches** test an atom against one candidate. See
  [version comparison](PMS.md#check-names-and-versions) and the
  [fixture](../../internal/resolve/version_live_test.go).

These tests exercise expression evaluation and version matching.
For the wider context, see the [PMS audit](PMS.md) and the
[compatibility suites](../../COMPATIBILITY.md).

## Update the matrix

Compare `profile-results.json` with [the profile snapshot](profile-stacking.json)
before updating it. For USE and version examples, run `python3 -B site/differences.py > /tmp/arise-differences.json` from
a clean checkout of the revision being compared. Review the changes against
[the saved snapshot](differences.json) before replacing it. The generator
retains review notes for identical inputs, outcomes, and EAPIs. Investigate
disappearing differences and record the resolution in the
[review plan](PMS_REVIEW.md). When changing a row’s `status`, add a
`reason` with the relevant PMS section or regression test.
Run `python3 -B site/build.py` and `python3 -B site/test_site.py` to
check the result.
