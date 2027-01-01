# When Portage can’t update world

If `emerge` reports a slot conflict, a masked dependency, or an unsatisfied
requirement, start by separating two questions. **Is the installed system
already inconsistent? Which change would break the proposed update?**
You can diagnose the problem, repair the system, and finish the update
with Arise. Returning to Portage is optional. If Portage already has an
active queue, resolve that interruption first.

Run [`arise rescue`](rescue.md#guided-repair)
in a terminal to diagnose the installed system and review a repair in one
session. It asks before making package changes. If the installed system
checks pass, [investigate the proposed update](#find-the-first-blocker).

If Python or emerge cannot start, [get the static binary](rescue.md#get-arise-without-emerge)
and [check the runtime](rescue.md#start-when-emerge-cannot-run). You can
[restore missing launchers](rescue.md#restore-missing-python-and-portage-launchers)
before you attempt an upgrade. Without a backup, run
[`arise rescue bootstrap`](rescue.md#start-portage-without-a-backup)
to check for a usable Python interpreter or shared library.

For an old installation, try [`arise --deep simulate @world`](rescue.md#comparing-world-updates).
Check package moves before treating a missing recipe as retired. The
migration preview shows which packages still need those modules today.
Leave them installed until you can verify the update and recheck the
system.

## Check the starting state

Save the original emerge command and the full conflict output. Wait for
any running package manager to finish. These checks need no Arise index.

```sh
arise doctor portage
arise doctor rescue
arise doctor vdb
```

- **Active Portage queue** — Preserve `/var/cache/edb/mtimedb` and review
  what Portage still expects to merge. A backup queue alone can be stale.
  Arise cannot resume a Portage job. Resolve the interruption before
  starting a separate repair.
- **Missing or invalid installed records** — Stop and
  [repair the installed database](rescue.md#repair-installed-dependencies)
  first. If the dependency check was withheld, the dependency count is unknown.
- **Installed dependency findings** — Run `arise doctor deps` and note
  the package with the unmet requirement and the providers it accepts.
  These problems already exist. A clean check can still leave an update
  blocked by a build dependency or a new version.

## Find the first blocker

Check that your profile and repositories are the ones you intend to use.
Run `arise index` to build or refresh Arise’s local index from those trees.
This writes the index without installing packages. Start with a search
that rules out cleanup and same-slot downgrades.

```sh
arise solve --no-removals --no-downgrades @world
```

Read the first `Unavailable` line. Look for the **consumer** that needs
something and the **provider** it can no longer use. If there are no
verified options, compare the unrestricted preview.

```sh
arise --verbose solve @world
```

Look for an additional consumer rebuild, a version held back, or repairs
needed before the world stage. A hold only applies to that proposal.
Neither command changes packages or passes its choices to emerge.

## Review testing keywords

If the blocker is a testing keyword such as `~amd64`, preview the package
you actually want. For example, Rakudo can need NQP, which in turn needs
MoarVM. A stable dependency can appear in the install count without
needing a keyword exception.

```sh
arise --pretend dev-lang/rakudo
arise explore dev-lang/rakudo --fixes
```

Arise checks the missing exceptions together. Compare the versions,
repositories, and planned removals before using the suggested command.
The preview leaves your configuration alone. If you accept the changes,
repeat the original preview to check the effective configuration.

In Explore, press `f` to see the proposed entries. For automation,
[read the repair suggestions](json.md#repair-suggestions) even on exit 1.
If the search stops without a verified proposal, try
`arise --pretend install --effort deep dev-lang/rakudo` to check more
candidates. A keyword exception alone cannot lift a package mask.

## Check for deferred updates

Run `arise --verbose -puDN @world`. A
**Partial @world update** warning lists the versions left out. Read the
phase errors above it. An old package may need a specific library during
removal while its replacement already needs the newer library. Arise
can retain those slots and verify the remaining actions separately.

Review the omitted versions for security updates before proceeding.
Rerun the preview after the independent upgrades. For a package still
held back, request its exact version with `--pretend` to inspect the
conflict. Explicit targets and resumed plans cannot use this fallback.

## Find a missing intermediate version

Suppose version 1 is installed, version 3 needs version 2 to build, and
version 2 has left the tree. Arise can search local Git
history without fetching, changing branches, executing ebuilds, or writing
to the installed database. Start with the exact version you want at HEAD.

```sh
arise rescue history =app-misc/tool-3
arise rescue history --fetch =app-misc/tool-3
arise --json rescue history --fetch --commits 2000 --timeout 45s =app-misc/tool-3
```

Read the direct failure first. A two-stage result names the commit that
still has version 2 and the HEAD commit for version 3. Arise checks each
stage against the projected installed packages under **current policy**.
It checks the return to HEAD without exposing the older recipe to the
solver. A failed return leaves the stage list empty.

* Use `--repo /path/to/repo` before `rescue` to select the active tree.
  The default search covers up to 512 first-parent commits, including
  HEAD, with a 15-second budget for the entire preview.
* If the search hits a shallow boundary and you trust the configured
  `origin`, add `--fetch`. Arise asks for ancestors of that exact commit
  only when it still has search budget. It reuses local objects, limits the
  incoming pack to 128 MiB, and removes temporary storage on exit. It leaves
  the branch, refs, index, and shallow boundaries alone. This fetch gets Git
  history only. You still need the selected source archives.
* Use an HTTPS origin without embedded credentials or redirects, or an
  absolute local mirror path. If the server refuses to serve an older
  commit, supply another trusted mirror containing it. For example,
  `arise --repo-url /mnt/mirror/gentoo.git rescue history --fetch =app-misc/tool-3`
  reads the local mirror directly. Arise never substitutes the mirror's tip.
* Use `--effort quick` to test the direct path alone. Normal allows two
  stages, deep three, and exhaustive five. Auto starts at normal and can
  extend to deep. Arise tries fewer installs first, preserving Git search
  order for ties. A recent backport can otherwise add an unnecessary build.
  The search is bounded by the commits, candidate count, attempts, and time
  available. All stages must upgrade the same package in the same
  slot and repository. Other dependencies must already be installed.
  A package can use its outgoing version to build its own replacement.
  For example, version 5 can require exactly 4 in `BDEPEND`. A runtime
  requirement for 4 would still prevent that same-slot upgrade.
* Dynamic ebuilds need a committed `metadata/md5-cache` entry matching
  the ebuild and its eclasses. Without one, Arise accepts only simple
  literal metadata assignments and comments. Selected distfiles must
  already pass their Manifest checks in the local cache.

**Before installing anything**, review the pinned commits, package files,
eclasses, profile differences, and security advisories. Hashes identify
the inputs. They cannot tell you whether an old build script is trustworthy.
Use a disposable copy of the system and a separate detached checkout of
each reviewed commit. Keep the same profile and policy. Rebuild the index
with `arise index` and preview each exact target with
`arise --pretend --oneshot install =app-misc/tool-2::gentoo`, substituting
the target for that stage. Stop if the plan differs. Review and approve
each install separately. After the return to HEAD, check `arise doctor
rescue` and `arise -puDN @world`. See the
[isolated rehearsal](testing/RESCUE_LAB.md#git-upgrade-rehearsal).

## Rehearse a replacement cycle

If a plan warns that removal hooks could lose a library, compare it with
`arise --strictness=pms -puDN @world`. The [default ordering policy](configuration-layout.md#plan-strictness)
can allow an upgrade that replaces the library first. PMS ordering can
defer part of the update or reject the plan.

To look for a staged upgrade that keeps the old library through removal,
run these previews with permission to read the target’s transaction journal.
If the journal is root-only, run them as root. Keep the real journal in
place so Arise can detect interrupted work.

```sh
arise --strictness=pms rescue cycles
arise --strictness=pms --json rescue cycles > cycles.json
```

Both commands are read-only. Arise checks which old packages must leave
while their providers are still installed. It includes dependents that
would lose their last working alternative. It then solves the full source
update again with those packages absent and pins their replacements by
version, slot, and repository. If any install from the original proposal
disappears, the rehearsal fails.

For example, a Firefox update can need a matching language pack before
`pkg_preinst` while the old Firefox still needs its old language pack
during removal. Changing the compiler cannot fix that ordering conflict.
Arise focuses retries on the blocked packages and their planned
dependents. If holding the providers leaves nothing to update, Arise
reports the conflict and points to `arise rescue cycles`.

If Arise reports an active journal, [check the interrupted package](rescue.md#resolve-an-interrupted-package)
before planning removals or restoring a set.

An older installed record can lack the function bodies needed for
removal. A preview never sources the recipe. Before starting an approved
uninstall, Arise checks that the stored recipe still
loads and supplies those hooks. If that fails, keep the package installed
and [rehearse recovery on a copy](testing/RESCUE_LAB.md#when-a-saved-hook-is-missing).

**Try this on a disposable clone first.** The two transactions are separate.
An interrupted build can leave applications missing. Check your backup,
boot media, disk space, and distfiles before considering removal. Keep the
same root, profile, and repositories throughout.

1. Review the printed uninstall preview. Stop if you need any listed program
   to build, boot, log in, or restore the system.
2. On the clone, save and approve the removal plan separately. Keep the
   recovery set. Leave the world file intact.
3. Run the printed `--oneshot` preview against the changed database. Check
   every replacement against `restore_targets` and compare the complete
   plan with `projected_actions`. Use `--preflight-only` to check recipes
   and policy. Stop on any difference and investigate before proceeding.
4. After installing the reviewed plan, run `arise doctor rescue` and
   `arise -puDN @world`. Test the affected programs.

If a slot conflict appears first, check whether a repository moved a
consumer while its local `package.accept_keywords` rule kept the old
name. Confirm the move in the repository's `profiles/updates` and review
the new package before transferring any keyword.

An update can also keep an installed package when a newer version fails
its `REQUIRED_USE` check. Look for a skipped version even when the plan
has no actions. Run the exact `arise --pretend =category/package-version::repo`
preview in the warning to see the constraint. If a move left a local
`package.use` rule behind, review the suggested replacement and repeat
the world preview after editing.

## What changed since the last world update?

Use the same root, configuration, repositories, and index as the update.
If another tool synced the repositories, refresh the index with `arise index`
first. These checks leave the comparison point intact.

```sh
arise history changes
arise --verbose history changes
arise -puDN @world
```

Look for a profile switch, a local policy edit, or a change to the slot,
USE requirements, or dependencies of an indexed ebuild. A package move
can leave a rule under the old name. Check `arise maintain moveinst --check`
and review the named rule before editing. For a newly applicable news item,
run `arise --pretend news display ID` using the ID in the report. A change in
applicability can bring an older item into the list.

Arise keeps one private comparison point after a successful, verified
`-u @world` run with installs. Previews, no-op plans, failed runs, resumes,
explicit exclusions, and deferred updates leave the previous point intact.
If none exists yet, use `arise history transactions` for recent Arise work
or `arise history` for package timings from the Portage log.

To check what became unused during that update, run
`arise --pretend depclean --since-last-update`. Review the timestamp and
each proposed removal. [Scoped cleanup and undo](rescue.md#preview-targeted-cleanup)
explain how to keep unrelated orphans and restore a reviewed cleanup.

The comparison shows net differences. Edits later reverted disappear.
It covers indexed versions of package names installed at the comparison
point. A missing ebuild in that index does not prove a package is obsolete.
Check the preview before deciding which changes explain a conflict.

## Review a news migration

Check whether an update needs work described
in a Gentoo news item. Start with relevant unread items. Use a date or
an item ID to include news you have already read.

```sh
arise news plan
arise news plan --since 1y
arise --verbose news plan --item 2026-04-16-python3-14
arise news plan --since 2026-01-01 --export migration.sh
```

Each step cites the English article, revision, and source lines. Check the
architecture, profile, and installed package conditions. Arise also honors
an explicit `Supersedes:` header naming an older item. It cannot infer
replacements or choose between alternatives described in prose.

Arise checks recognized package installs, updates, and untargeted depclean
instructions against the current installation. Each preview stands alone.
Run `arise index` if the package index is missing. The planner checks up to
32 distinct operations per report. Use `--item` to narrow a large review.
Configuration edits, environment overrides, pipelines, removal commands,
and unsupported syntax need manual review. Use `--verbose` for full text.

Inspect `migration.sh` before running `sh migration.sh` in the same environment.
This private script rechecks the plan before each step and runs previews
only. It pauses at manual instructions. Type `reviewed` to continue or
anything else to stop. It never executes article text or marks news read.
After changing packages or policy, generate a fresh plan and review the
remaining instructions. Export requires a new filename.

## Spend more time on a difficult conflict

Give the solver more room to try
lifting version holds or search for a staged repair.

```sh
arise solve --effort deep --no-removals --no-downgrades @world
arise --resolver-timeout=15m rescue plan --effort exhaustive dev-lang/python
```

The second command checks the whole installed dependency state. If a
different package blocks it, inspect `arise doctor deps` and try
`arise rescue plan` without a target. See [effort levels and limits](rescue.md#choose-how-far-to-search).

## Review coordinated USE changes

Try a blocked package on its own.
Use the same version and slot constraints that failed.

```sh
arise --pretend --verbose install '=sys-cluster/ceph-20.1.1-r1'
```

The command still exits with an error for a blocked request. Look for a
validated preview. Review its entire list of `package.use` edits together
and check each downgrade. If a second option disables a feature, decide
whether you can live without it. **Pick one proposal.** Combining their
edits gives you a different policy that Arise has not checked.

For example, disabling `mgr` can drop a feature needed by a Ceph manager.
Before accepting a libfmt downgrade, check its consumers with
`arise why dev-libs/libfmt:0`.

Arise leaves your configuration alone. To test edited policy in a copy
of your Portage configuration, make sure its profile link points to the
intended profile. Use the same target in the next preview.

```sh
arise --portage-config-root /path/to/portage-copy --pretend --update --complete-graph install '=sys-cluster/ceph-20.1.1-r1'
```

## Example — an OpenMP conflict

One update needed OpenMP 23. The installed llama-cpp still required
`llvm-runtimes/openmp:0/22.1=`. Its old ebuild was gone. A local
keyword rule still used the name from before a repository move.

Start with `arise -puDN @world`. Here is the relevant part of a
[small reproduction](performance-results.md#administrator-effort).

```text
gentoo moved sci-misc/llama-cpp to sci-ml/llama-cpp. The old keyword rule no longer applies.
  Review   /etc/portage/package.accept_keywords/llama:2
  Replace  sci-misc/llama-cpp ~amd64
  With     sci-ml/llama-cpp ~amd64
  Verified preview with sci-ml/llama-cpp-1.1.1  |  3 installs  |  0 removals
```

Arise tested that edit in memory. Check the file, including any pending
[configuration updates](rescue.md#merge-and-restore-protected-configuration).
If you still want the testing keyword, change only the package name and
repeat the preview. Package counts, repository, and path vary by system.

If the change is unverified, another dependency may still prevent the
upgrade. Inspect the installed consumer, the available versions, and
the local policy before changing anything.

```sh
arise why llvm-runtimes/openmp:0
arise inspect sci-ml/llama-cpp
arise doctor package-policy
```

## Preview the smallest repair

After correcting a rule, repeat the Arise preview. If the
installed system itself needs repair, inspect the proposed stages.

```sh
arise doctor deps --suggest
arise --verbose rescue plan
```

Check every proposed removal against your world selections, services, and
local software. Use `arise why` on a package before considering its removal.
If you only need to rebuild one consumer, preview that slot and its
prerequisites separately. For the example above, use

```sh
arise --pretend --oneshot --complete-graph install sci-ml/llama-cpp:0
```

**Stop if the plan is unverified.** A bounded search can run out of
options. Recheck the named package, profile, masks, and USE requirements.
If the failure persists, include both previews in a [bug report](bug-report.md).
Avoid forcing a merge with `--nodeps` or uninstalling a list copied from
solver output.

For a verified repair, back up the installed database, world files,
configuration, and application data. Check `arise recover status` for
unfinished Arise transactions. Follow the [review and approval steps](rescue.md#apply-a-reviewed-repair)
to preview exactly what Arise would execute. A solver report alone cannot
authorize a repair. Keep the first recovery set path for
[rollback review](rescue.md#preview-a-rollback).

## Finish the update with Arise

After each repair, compare the findings with your starting point. Once
the blocking issue is resolved, save a fresh preview under an unused name.

```sh
arise doctor rescue
arise --pretend --update --deep --newuse --save-plan world-review-1 @world
```

Review the package versions, rebuilds, removals, USE changes, and warnings.
Stop if verification fails. If Arise defers an update, decide whether the
remaining changes are useful on their own. Check whether a deferred
package needs a security fix before proceeding.

To run the reviewed transaction, use
`arise --ask --update --deep --newuse --approve-plan world-review-1 @world`.
If the plan changes, save a new preview and review it again. After the
update, run `arise doctor rescue`, check affected services, and repeat
`arise -puDN @world` to see what remains.

## Hand the update back to Portage

**Optional.** If you normally use Portage, you can return to it after
the repair instead. Finish any active Arise transaction first. Repeat
your original emerge command in pretend mode and review its own proposal.

```sh
emerge --pretend --verbose --update --deep --newuse @world
```

Check that the original blocker is gone. The package managers can choose
different updates. An Arise approval applies only to the Arise plan.
