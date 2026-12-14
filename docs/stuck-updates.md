# When Portage can’t update world

If `emerge` reports a slot conflict, a masked dependency or an unsatisfied
requirement, start by separating two questions. **Is the installed system
already inconsistent? Which change would break the proposed update?**
You can use Arise to investigate both and still have Portage do the upgrade.

These commands use Arise 0.0.67 or later on the running system. If emerge
cannot start, use the [static binary and recovery checks](rescue.md#start-when-emerge-cannot-run).
You can get the amd64 binary from [GitHub releases](https://github.com/airencracken/arise/releases/latest).

**Using a development build after 0.0.67?** Run [`arise rescue`](rescue.md#guided-repair)
in a terminal to diagnose the installed system and review a repair in one
session. It asks before making package changes. If the installed system
checks pass, [investigate the proposed update](#find-the-first-blocker).

If Python or emerge cannot start, development builds can also
[restore missing launchers](rescue.md#restore-missing-python-and-portage-launchers)
before you attempt an upgrade. Without a backup, run
[`arise rescue bootstrap`](rescue.md#start-portage-without-a-backup)
to check for a usable Python interpreter or shared library.

For an old installation, try [`arise --deep simulate @world`](rescue.md#comparing-world-updates).
Check package moves before treating a missing recipe as retired. The
migration preview shows which packages still need those modules today.
Leave them installed until you can verify the update and recheck the
system. See the [two historical examples](audits/BOOTSTRAP_2026-12-14.md).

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

## Spend more time on a difficult conflict

In a development build after 0.0.67, give the solver more room to try
lifting version holds or search for a staged repair.

```sh
arise solve --effort deep --no-removals --no-downgrades @world
arise --resolver-timeout=15m rescue plan --effort exhaustive dev-lang/python
```

The second command checks the whole installed dependency state. If a
different package blocks it, inspect `arise doctor deps` and try
`arise rescue plan` without a target. See [effort levels and limits](rescue.md#choose-how-far-to-search).

## Review coordinated USE changes

With a development build after 0.0.67, try a blocked package on its own.
Use the same version and slot constraints that failed.

```sh
arise --pretend --verbose install '=sys-cluster/ceph-20.1.1-r1'
```

The command still exits with an error for a blocked request. Look for a
validated preview. Review its entire list of `package.use` edits together
and check each downgrade. If a second option disables a feature, decide
whether you can live without it. **Pick one proposal.** Combining their
edits gives you a different policy that Arise has not checked.

In the [Ceph test](audits/USE_AND_REBOOT_2026-12-14.md), the smaller
option disabled `mgr`. If you run a Ceph manager, keep the first proposal
for review. Both options would downgrade libfmt on that host. Check other
consumers with `arise why dev-libs/libfmt:0` before proceeding.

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
against the repository move. In our [test copy](audits/TREE_FOLLOWUP_2026-12-12.md#world-alternatives),
carrying the existing testing preference over to the new name made
1.1.1 eligible. After separate dependency repairs, the
[95-action upgrade](audits/STABILIZATION_0.0.67.md) completed without a
version hold. Only carry a rule forward if you still want that package
on the testing keyword.

In a [later guided repair test](audits/GUIDED_RESCUE_2026-12-14.md#world-previews),
the dependency repairs alone left a 70-action world preview with Firefox
held. Moving just that keyword entry in a separate configuration copy
produced a 92-action preview without holds. After a repair, rerun
`arise solve @world` to see which update constraints remain.

## Preview the smallest repair

After correcting a rule, try the original emerge preview again. If the
installed system itself needs repair, inspect the proposed stages.

```sh
arise doctor deps --suggest
arise --verbose rescue plan
```

Check every proposed removal against your world selections, services and
local software. Use `arise why` on a package before considering its removal.
If you only need to rebuild one consumer, preview that slot and its
prerequisites separately. For the example above, use

```sh
arise --pretend --oneshot --complete-graph install sci-ml/llama-cpp:0
```

**Stop if the plan is unverified.** A bounded search can run out of
options. Recheck the named package, profile, masks and USE requirements.
If the failure persists, include both previews in a [bug report](bug-report.md).
Avoid forcing a merge with `--nodeps` or uninstalling a list copied from
solver output.

For a verified repair, back up the installed database, world files,
configuration and application data. Check `arise recover status` for
unfinished Arise transactions. Follow the [review and approval steps](rescue.md#apply-a-reviewed-repair)
to preview exactly what Arise would execute. A solver report alone cannot
authorize a repair. Keep the first recovery set path for
[rollback review](rescue.md#preview-a-rollback).

## Hand the update back to Portage

After each change, compare the findings with your starting point.
Repeat your original emerge command with `--pretend` and the same options.
For a deep world update with USE changes, run

```sh
arise doctor rescue
emerge --pretend --verbose --update --deep --newuse @world
```

Check that the original blocker is gone and that the proposed rebuilds,
downgrades and USE changes make sense before proceeding with Portage.
If a different conflict appears, trace that consumer next.
