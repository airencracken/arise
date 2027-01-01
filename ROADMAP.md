# Arise after 0.1.0

**Make easy things trivial. Make hard things possible.**

## 0.1.14 · Testing keyword previews

[Review a chain of testing dependencies](docs/stuck-updates.md#review-testing-keywords)
in one preview. Arise checks each version and repository before suggesting
a combined edit.

## 0.1.13 · Deep updates and rescue approvals

[Compare install-time dependencies](docs/releases/0.1.13.md) when a deep
update changes. Rescue previews now distinguish display annotations from
changes to the actions you approved.

## 0.1.12 · Mounted Prefix recovery

[Review missing launchers and build tools](docs/releases/0.1.12.md)
from a working host. A changed target directory invalidates the approved
plan. The [rescue guide](docs/rescue.md) includes a static download and
verification instructions.

## 0.1.11 · Interactive resolution

[Compare USE fixes across Pending requests](docs/dashboard.md#resolve-conflicts-together),
[preview flag costs](docs/dashboard.md#preview-flag-costs), inspect keyword differences, and [try keeping packages during depclean](docs/dashboard.md#keep-packages-during-a-cleanup-preview).
[Trace installed dependencies](docs/dashboard.md#follow-installed-dependencies),
[compare two drafts](docs/dashboard.md#compare-two-drafts),
[search with build constraints](docs/dashboard.md#search-with-build-constraints),
and [investigate a slow build](docs/dashboard.md#investigate-a-slow-build)
from the CLI or dashboard. The [design notes](docs/planning/INTERACTIVE_RESOLUTION.md)
cover goal-driven searches, rescue, history, and performance targets.

## 0.1.10 · Review changes before committing

The [optional dashboard](docs/dashboard.md) lets you try changes,
compare their cost, and approve one step at a time. The same operations
are available from the CLI. See the [release notes](docs/releases/0.1.10.md)
and the [remaining work](PUNCHLIST.md).

### Deferred beyond 0.1.10

- **Remote rescue from a Maize initramfs.** Explore a Charmbracelet Wish
  server behind an opt-in `wish` USE flag requiring `tui`. A machine that
  cannot start its normal SSH daemon could expose the Arise rescue dashboard
  before switching to the installed root. Keep the local console usable.
  Require explicit activation, a trusted host identity, and operator public
  keys. Start with read-only inspection of a selected mounted root. Exclude
  shells, forwarding, and command execution. Test authorization failures,
  disconnects, and shutdown before switch-root in a disposable VM. Keep
  [existing SSH access](docs/dashboard.md#remote-review) for running hosts.
- **Interactive dependency graphs.** Keep DOT and Mermaid export. Prototype
  navigation on a large plan with cycles and shared dependencies before
  committing to an in-terminal renderer.
- **Full profile migration simulation.** Extend the [profile plan](docs/profile-inspection.md#preview-an-update-under-another-profile)
  with checks for filesystem layout, ABI transitions, and required migration
  steps. Rehearse those steps on disposable roots before offering execution.
- **Persistent CFLAGS edits.** Keep compiler experiments session-local until
  we can show the exact configuration diff, preserve inherited settings,
  and undo a change.
- **Automatic upgrades through repository history.** Keep historical
  candidates reviewable. Prove each intermediate plan can be validated,
  interrupted, and recovered before chaining upgrades.

## 0.1.5 priorities

Reduce the work required to diagnose, review, and verify an upgrade. Measure
what a person has to decide and how much evidence an agent has to read.

| Priority | Work |
| --- | --- |
| P0 | Include the doctor and recovery improvements. Verify and rank repair suggestions, expose structured diagnostic evidence, and benchmark administrator effort. |
| P1 | Start with `arise doctor health`, review `arise history transactions`, and repeat the [five-step upgrade rehearsal](docs/testing/RESCUE_LAB.md#five-step-upgrade-rehearsal) on both [long-lived installations](#long-lived-installations). |
| P2 | Explain changes with `arise history changes`, find [intermediate versions](docs/stuck-updates.md#find-a-missing-intermediate-version) with `arise rescue history`, and turn applicable news into reviewable steps and optional scripts. |

Start with the [blocked upgrade guide](docs/stuck-updates.md#example--an-openmp-conflict),
[JSON evidence](docs/json.md#repair-suggestions), and
[administrator effort benchmark](docs/performance-results.md#administrator-effort).
The [punchlist](PUNCHLIST.md) tracks individual tasks. The older themes
below give background on the work still in progress.

## 0.1.1 · Failure recovery

The [rescue lab](docs/testing/RESCUE_LAB.md) covers metadata repairs,
interrupted builds, and an interrupted uninstall. The [replacement
cycle fixture](docs/performance-results.md#planning-a-world-update)
checks which providers are available during removal and installation.

Before recommending a live world update, test the complete transaction
on a disposable copy with matching package versions and policy. Interrupt
a rebuild, recover it, reboot, and check workloads and service data. Compare
the remaining world plan and installed dependency findings with the
baseline. Keep the [release checks](misc/RELEASE.md) separate.

Expand fault tests to cover disk and inode exhaustion, damaged archives
and package records, competing operations, and another interruption during
recovery. Alternate Arise and Portage across compiler, libc, and package
manager upgrades. Record what committed, which files and selections changed,
and when an operator must intervene.

## 0.1.2 · Guided rescue

Connect [mounted-root diagnostics and detached stage3 repairs](docs/rescue.md#restore-missing-build-tools-from-a-detached-stage3)
in one guided session. Start with a read-only diagnosis even if the target
cannot run Python, emerge, or a shell. Distinguish missing files, stale
metadata, ABI drift, and policy conflicts.

Show the smallest repair that satisfies affected consumers, its evidence,
downloads, disk requirements, rebuilds, removals, and configuration changes.
Revalidate approval, preserve rollback data, and check the result after
each stage. Stop for new decisions and report outstanding problems.

### Proposed Python bootstrap levels

Start with the least invasive option that can restore a usable interpreter.
These levels describe a proposed recovery order. The existing
[launcher and bootstrap commands](docs/rescue.md#start-portage-without-a-backup)
cover parts of levels 1 and 2. The [six startup trials](docs/audits/BOOTSTRAP_2026-12-14.md)
required surviving Python libraries and Portage modules.

| Level | Recovery source | What to try |
|---|---|---|
| 1 | Installed files | Bypass a broken dispatcher or restore missing links from verified ownership records. |
| 2 | Installed shared library | Link a temporary interpreter against the matching libpython and use the surviving standard library. |
| 3 | Local binary packages | Verify cached archives and extract a compatible private runtime with its dependencies. |
| 4 | Trusted binhost | Fetch signed packages for the target architecture, ABI, and required libraries. |
| 5 | Detached stage3 | Use a verified, separate runtime to repair a mounted target without relying on its interpreter. |
| 6 | Verified source | Build a minimal CPython with the surviving native toolchain and no installed Python. |

Preview the required inputs, trust checks, and writes before changing
levels. Never silently fetch code or relax verification. Keep the temporary
runtime separate from the target. Use Arise to repair installed packages
and rebuild consumers, then verify the normal interpreter, imports,
dispatchers, and emerge. Preserve the original world file and local edits.

**Acceptance test.** In a disposable guest, remove every Python executable,
libpython, standard library, python-exec, Portage module, and cached Python
package. Start with static Arise, a trusted repository snapshot, a native
toolchain, and verified sources. Interrupt the repair, resume it, finish
a world update, reboot, and verify both package managers.

## 0.1.3 · Difficult upgrades

Preserve the fast path for routine plans. On difficult graphs, compare
bounded backtracking with a constraint solver. Explain a small conflicting
set and rank alternatives by removals, downgrades, USE changes, rebuilds,
and administrator policy. Expose the search budget and exhausted limits.

Test cycles, temporary bootstrap configurations, old profiles, and upgrades
that require intermediate versions. Rehearse historical repository steps
with pinned inputs and explicit trust decisions. Measure solved cases,
invalid plans, time, and memory against the same inputs in other managers.

### Proposed rescue tools

Start with [what changed since the last recorded world update](docs/stuck-updates.md#what-changed-since-the-last-world-update).
Use those differences to narrow the search for an intermediate version.
Test the old and current trees in separate directories, including a
detached Git checkout. Keep the administrator's active branch and local
edits intact. Recheck the installed state and obtain approval at each stage.

**Find an intermediate version in Git.** The [Git rehearsal](docs/testing/RESCUE_LAB.md#git-upgrade-rehearsal)
exercises `arise rescue history` with a blocked upgrade from 1 to 3 through
version 2. The preview checks increasing versions within one slot and
repository. Broader migrations still need manual review.

**Turn relevant Gentoo news into a checklist.** [News planning](docs/stuck-updates.md#review-a-news-migration)
checks recognized package commands independently. The [rehearsal](docs/testing/RESCUE_LAB.md#news-migration-rehearsal)
tests exported review scripts against changed inputs and manual instructions.

## 0.1.4 · Time to a usable system

Use build history and the dependency graph to estimate the critical path.
Coordinate package concurrency with compiler jobs. Adapt to available
CPU, memory, space, and inodes while retaining the minimum safe budget
for a single job. Compare eligible binary packages under the same trust
and USE policy.

Measure time to a verified, usable installation, peak resources, estimate
error, and work lost on interruption. Include small updates, large compiler
graphs, desktop stacks, and pathological resolver cases. Keep planning
benchmarks separate from actual build times.

## Platform and administration coverage

Prioritize Hardened, musl, arm64, and booted OpenRC and systemd guests.
Expand Prefix, enforcing Gentoo SELinux, and cross-compilation coverage.
Add RISC-V and PowerPC as runners become available. Track which tests
actually booted a system and which only inspected a mounted tree.

Audit existing commands before adding new ones. Make it easy to explain
why a package is installed, masked, or being rebuilt, where a USE choice
came from, and what changed since the last sync. Improve history, disk
accounting, profile migration previews, and three-way configuration merges.
Keep results accessible through plain text and versioned JSON. Consider an
optional terminal interface for reviewing complex plans and merges.

## Long-lived installations

A Gentoo system accumulates years of decisions. When a package moves, a
profile retires, or a default changes, show which local choices still work
and which need attention. Carry forward the choices that still apply. For
the rest, explain the consequences and let the administrator decide.

Test the same installation through successive repository snapshots, then
skip several snapshots to simulate a long gap between updates. Keep a
record of the administrator's decisions. A later update should only ask
the same question again if something relevant has changed.

Measure the work people do alongside the time Arise takes. Count repeated
prompts, manual edits, and steps that require another tool. After a reboot,
check that the administrator can still use the system as before.

## Across releases

- Move reusable parsing, profile evaluation, repository and installed
  state readers, binary inspection, and conformance cases into
  [Gentooling](https://github.com/airencracken/gentooling).
- Keep fixtures portable, version the adapter contract, and publish small
  reproductions of [manager disagreements](docs/compatibility/DIFFERENCES.md).
  Treat the specification, interoperability, and recovery as separate checks.
- Replay the [PMS audit](docs/compatibility/PMS_RESULTS.md) on release
  commits. Keep the release gates independent of a particular workstation.
