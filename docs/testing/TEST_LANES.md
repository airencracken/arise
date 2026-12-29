# Test execution lanes

## Verify package cleanup

Run `make test-cleanup` on a Gentoo host with Bubblewrap. The disposable
roots exercise a broken dependency baseline, stale approvals, a kill in
the second removal, journal rollback, package restoration, and the
difference between newly orphaned and previously unused packages.

## Compare installed systems with emerge

Use an idle Gentoo root with a current Arise index. Repeat on each profile
you support. Keep captures private since they include installed packages,
USE flags, and selection policy. Choose a fresh directory each time.

```sh
make build
go build -o ./arise-plan-compare ./cmd/arise-plan-compare
./arise-plan-compare --arise ./arise --deep --newuse --check-differences --capture-dir ./world-before
./arise-plan-compare --arise ./arise --deep --newuse --check-differences --target @system
./arise-plan-compare --replay-dir ./world-before --check-differences --json
```

Both live commands run pretend plans. Offline replay verifies the capture
and reruns validation without launching either manager. The comparison
models the serial merge sequence printed by emerge with one job. It cannot
establish what a parallel scheduler would do. Recapture older multi-action
previews that lost the original order.

When emerge skips updates, inspect `portage_skipped` and
`absent_from_partial_portage_plan`. The separate
`requirements_lost_if_skipped_providers_change` field tests which installed
consumers would break if only the named providers changed. It excludes
existing failures. The comparison stays inconclusive even when every extra
action has an explanation.

With `--check-differences`, only `match` and `intentional` pass. Both require
equivalent, independently validated final states. An intentional difference
is an extra same-version Arise rebuild with a structured `phase_env_repair`
marker. A shared reinstall never counts as extra. Older Arise binaries
without the marker leave extra actions unexplained.

Inspect `differences`, `state_differences`, and the validation violations
in JSON for other results. A `regression-candidate` means only Arise failed
independent validation. Confirm it against an earlier build on the same
snapshot. A failed command, missing validation, or truncated comparison is
inconclusive. Without the extra check, the existing acceptance policy can
allow valid plans with different selections.

## Ordinary regression suite

`make test` runs `go test ./...` and Bash worker syntax checks. It does not
perform live package-manager operations, but it is not a no-subprocess or
no-socket suite. Some tests start loopback HTTP servers, run Bash workers,
cross-read artifacts with installed Portage Python, or exercise filesystem
transactions in temporary roots. Capability-dependent tests report skips when
the required executable is unavailable.

A sandbox that prohibits local listeners can fail this lane even when the code
is correct. Run it in a test environment that permits those listeners and
inspect skips before claiming real-worker coverage. Never redirect fixture
ROOT/VDB paths to the host to bypass an isolation failure.

`make test-race` checks internal packages. CLI concurrency also needs
`go test -race ./cmd/arise`. Coverage commands and dated measurements are in
[COVERAGE.md](COVERAGE.md); percentages from different lanes are not comparable.

## Small server world update

Use this for frequent full updates. Keep a separate desktop guest for
compiler changes, GUI packages, and replacement cycles. Always run a whole
plan. If the [server check](../../scripts/check_server_world.py) flags a
large build, move the entire run to the longer test queue. Keep the
profile and package selection intact.

Start with a verified amd64 OpenRC stage3 in a disposable guest. Use its
`default/linux/amd64/23.0` profile, a pinned Gentoo tree, and an empty
world file. Add `www-servers/lighttpd` to world. Set
`www-servers/lighttpd -brotli -lua` in `package.use` for a static file
server. Record both choices. Copy the candidate and the check script to
the guest. Check the baseline before building. If you exclude the root
`/dev` tree during extraction, keep nested directories named `dev`. The
dhcpcd package installs a plugin under `/usr/lib64/dhcpcd/dev/`.

```sh
arise doctor vdb
arise doctor deps
arise doctor linkage
arise index
arise --json --pretend --save-plan server --jobs 2 --compiler-jobs 4 -uDN @world >before.json
python3 check_server_world.py before.json
```

Review the complete plan. Verify the sources with `arise --fetchonly -uDN @world`.
Only on the disposable guest, apply the reviewed plan.

```sh
arise --preflight-only --approve-plan server --jobs 2 --compiler-jobs 4 -uDN @world &&
arise --approve-plan server --jobs 2 --compiler-jobs 4 -uDN @world
```

Reboot the same disk and compare world with the original selection.
Check the journals and installed dependencies. Serve a known file with
Lighttpd bound to loopback, fetch it with curl, and compare the bytes.

```sh
arise recover status
arise doctor vdb
arise doctor deps
arise doctor linkage
arise --pretend revdep-rebuild
arise --json --pretend --jobs 2 --compiler-jobs 4 -uDN @world >after.json
python3 check_server_world.py --after after.json
```

The checker requires a verified plan without conflicts, removals, or
deferred updates. Use `--reference before.json` to compare options and
ordered actions on a fresh copy. Each guest needs its own plan approval.

**December 17 guest results.** A fresh guest with the verified OpenRC
stage3 `20261217T134558Z` and Gentoo tree `f33e2216e37c` completed all 11
source actions in one run with `userpriv usersandbox` requested. The
guest started with 292 records. After reboot, all 298 records passed
the VDB and dependency checks, world was unchanged, and the next deep
preview had zero actions. Lighttpd served the exact probe file to curl on loopback.

**Rollback and retry.** On a copy of the upgraded disk, we restored the
five saved packages twice, rebooting and verifying the set after each
restore. Both runs retained all six additions, a local edit to the new
Lighttpd configuration, and the original world selection. The next plan
requested exactly the five rebuilds. After applying them and rebooting,
the plan was empty again. An edit to `make.conf` blocked restoration
until we put the original file back.

**Protected configuration.** A separate Lighttpd reinstall stopped during
backup. The original record listed `/usr/sbin` as a directory on a system
where it links to `bin`. The [fix](../../internal/contents/layout.go) let
the saved job resume. We then edited the active config again. Restoration
kept that edit, removed the outgoing package’s unchanged default, and
staged the saved version for review. A second restore kept just one copy.

**Interrupted pruning.** With two verified sets, a test build killed its
own process after retiring the older set and before deleting its contents.
After reboot, the ordinary binary reclaimed exactly the five unreferenced
objects from the preview. The next preview was empty. We restored the
retained Lighttpd set and verified it across another reboot.

**Fixture correction.** The initial 292-package image lacked dhcpcd’s
`udev.so`. We restored the matching file from the verified stage3 archive
in the rollback guest and repeated the Lighttpd restore. After reboot,
all 298 records passed VDB, dependency, and ELF checks. The reverse
dependency scan, installed checks for both packages, and HTTP probe passed.
This was a process interruption with an orderly guest shutdown. Sudden
power loss remains untested.

An earlier run with `-userpriv` committed the first ten packages.
Lighttpd failed during documentation
installation because the worker’s Bash invocation prevented an eclass
from restoring pathname expansion. With the corrected worker, the resume
preview matched the sole remaining package. After applying it and
rebooting, the same checks passed.

## Live Portage comparisons

`make test-integration` enables the `live_portage` tag for host-tree reference
comparisons. `make bench-compare` runs the corresponding host-tool performance
lane. `make test-live-portage-compile` checks compilation without running these
comparisons. Record the repository/profile/VDB/configuration snapshot and
reference-tool versions alongside results.

These reference lanes inspect live metadata and run pretend/query commands;
they must not merge, uninstall, sync, or edit the host configuration. External
commands have class-specific deadlines, isolated process groups, and descendant
cleanup. The emerge reference adds `-news` to FEATURES to avoid news bookkeeping
while preserving dependency resolution.

Some tagged phase differentials build synthetic repositories and compare
normalized environments, images, and config protection in disposable roots.
They do not constitute a live-system upgrade or a fresh-stage3 acceptance run.

## Disposable-root mutation tests

The ordinary suite contains synthetic merge, journal, source/binary worker,
and recovery tests under temporary roots. Tagged comparisons extend that
coverage using Portage as a reference. Report which tests actually executed,
including required sandbox or filesystem capabilities, rather than treating
all capability skips as successful end-to-end validation.

An install/upgrade/unmerge smoke cycle must verify payloads, VDB, world,
configuration, and journal outcomes. Interruption tests must demonstrate retry
or rollback, not merely return an error.

Run `make static` and `python3 scripts/check-parallel-resume.py ./arise`
on Gentoo with Bubblewrap, GCC and util-linux `script`. The test interrupts
six source builds twice, resumes them and checks world selections. It then
introduces a broken dependency in the disposable root. Guided rescue must
refuse an unverified plan, respect declined prompts, reject piped approval
and back up packages before repair. Both an upgrade and a same-version
rebuild must clear the finding while preserving world.

## Privileged and fresh-system gates

Read-only reference capture requiring privilege is documented in
[REFERENCE_FIXTURES.md](../../misc/REFERENCE_FIXTURES.md). It is distinct from
ordinary tests and does not authorize live mutation.

The [fresh-stage3 runbook](../fresh-stage3.md) is a separate acceptance gate.
A passing Go suite, a disposable fixture, or an earlier development-host update
does not replace a recorded clean-image maintenance and recovery run.

## Hardened stage3 regression checks

Preserve installed environments as complete shell programs. Apply effective
profile policy after IUSE defaults, including a profile that disables
`dev-libs/libpcre2[jit]`. In the 0.0.23 fixture both managers produced the
same 65-package `-uDN @world` plan with six new packages, one upgrade, and 58
reinstalls. Arise passed the previously failing `net-misc/curl` lifecycle
preflight. Compare versions and actions when repeating the test on a new tree.

Check that `--verbose` retains the complete artifact stream without adding
ANSI sequences to automatic redirected or JSON output. Automatic color
honors `NO_COLOR`, Portage's `NOCOLOR`, and `TERM=dumb`.
