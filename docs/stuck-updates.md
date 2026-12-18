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

## Check for deferred updates

With the development build, run `arise --verbose -puDN @world`. A
**Partial @world update** warning lists the versions left out. Read the
phase errors above it. An old package may need a specific library during
removal while its replacement already needs the newer library. Arise
can retain those slots and verify the remaining actions separately.

Review the omitted versions for security updates before proceeding.
Rerun the preview after the independent upgrades. For a package still
held back, request its exact version with `--pretend` to inspect the
conflict. Explicit targets and resumed plans cannot use this fallback.

## Rehearse a replacement cycle

With the development build, use this when the old and new packages need
different versions of the same library during their install or removal hooks.

```sh
arise rescue cycles
arise --json rescue cycles > cycles.json
```

Both commands are read-only. Arise checks which old packages must leave
while their providers are still installed. It includes dependents that
would lose their last working alternative. It then solves the full source
update again with those packages absent and pins their replacements by
version, slot, and repository. If any install from the original proposal
disappears, the rehearsal fails.

If Arise reports an active journal, [check the interrupted package](rescue.md#resolve-an-interrupted-package)
before planning removals or restoring a set.

An older installed record can lack the function bodies needed for
removal. A preview never sources the recipe. Before starting an approved
uninstall, the development build checks that the stored recipe still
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

One update needed OpenMP 23, but the installed llama-cpp still required
`llvm-runtimes/openmp:0/22.1=`. Before removing a compiler or changing
keywords, trace the requirement. Substitute the provider and consumer
from your own error.

```sh
arise why llvm-runtimes/openmp:0
arise inspect sci-ml/llama-cpp
arise doctor package-policy
```

1. `why` showed llama-cpp among the packages using OpenMP.
2. `inspect` showed llama-cpp 0.7.0 installed and 1.1.1 marked
   `keyword_masked`. Rebuilding the old version was also blocked because
   its ebuild was gone.
3. `doctor package-policy` flagged a stale `package.accept_keywords`
   entry for `sci-misc/llama-cpp`. The package had moved to `sci-ml`.

Check pending [configuration updates](rescue.md#merge-and-restore-protected-configuration)
against the repository move. Only carry a rule forward if you still
want that package on the testing keyword. Rerun `arise solve @world`
to see which constraints remain.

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
