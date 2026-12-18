# Arise after 0.1.0

**Make easy things trivial. Make hard things possible.**

The next milestone is a system that an administrator can interrupt,
inspect, and recover with confidence. These are proposed release themes.
The [punchlist](PUNCHLIST.md) tracks individual tasks and acceptance
criteria. A reproducible failure can change the order.

## 0.1.1 · Failure recovery

Start with the [rescue lab](docs/testing/RESCUE_LAB.md). Reproduce a
real dependency report offline. Group findings by the provider or
constraint that could explain them. Reduce each group to a small
fixture and check it with Portage and pkgcore before choosing a repair.

In disposable, bootable guests, interrupt source upgrades, binary
replacements, and removals at each commit boundary. Exercise disk and
inode exhaustion, corrupt archives, damaged package records, competing
operations, and a second interruption during recovery. Alternate Arise
and Portage. Include upgrades to the compiler, libc, and package manager.

For every interruption record what committed, what can resume, what
requires an administrator, and whether a second recovery is safe. Check
file contents, ownership, permissions, package records, world selections,
boot, and service data. Publish the failures as well as the passes.

## 0.1.2 · Guided rescue

Make `arise rescue` useful from a live environment even when the target
cannot run Python, emerge, or its own shell. Start with a read-only
diagnosis. Separate missing files, stale metadata, ABI drift, and policy
conflicts. Show which observations support each conclusion.

Propose the smallest repair that satisfies the affected consumers. Show
downloads, disk requirements, rebuilds, removals, and configuration changes.
Revalidate the approved plan, preserve rollback data, and check the result
after every stage. Report remaining problems and stop before any new
unapproved action. Exercise detached stage3 donors and mounted roots.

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

**Find an intermediate version in Git.** If the current tree has no safe
upgrade path, let the operator opt into a bounded search of local Gentoo
history. Inspect a pinned repository snapshot in isolation, leaving the
active checkout untouched. Show why the older version helps, what trust
and security checks it needs, and how the next stage returns to the current
tree. Reject dead ends before recommending a downgrade.

**Turn relevant Gentoo news into a checklist.** Show the source item,
applicability, and suggested order of operations. Translate recognized
package operations into a preview against the target root. Leave prose,
configuration edits, and unrecognized commands for manual review. Offer a
reviewable plan or an optional script that the operator can inspect and run.
Generate the script from validated operations. Never evaluate shell text
from news. Stop at manual steps and recheck state before continuing.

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

## 0.1.5 · Platform and administration coverage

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

## Across releases

- Move reusable parsing, profile evaluation, repository and installed
  state readers, binary inspection, and conformance cases into
  [Gentooling](https://github.com/airencracken/gentooling).
- Keep fixtures portable, version the adapter contract, and publish small
  reproductions of [manager disagreements](docs/compatibility/DIFFERENCES.md).
  Treat the specification, interoperability, and recovery as separate checks.
- Replay the [PMS audit](docs/compatibility/PMS_RESULTS.md) on release
  commits. Keep the release gates independent of a particular workstation.
