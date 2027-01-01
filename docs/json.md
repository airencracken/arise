# JSON reports and previews

Put `--json` before the command. Human-readable output remains the default
for normal queries. The examples use `jq` to select fields. Arise itself
does not require it.

```sh
arise --json installed --best dev-lang/python sys-apps/arise | jq '.results[]'
arise --json info --value CHOST CFLAGS | jq '.results | from_entries'
arise --json --pretend dispatch-conf | jq -r '.results[].new'
```

## Reading a result

On a system with no matching package, `arise --json installed --has cat/pkg`
exits 1 and writes one document to stdout.

```json
{"schema":1,"command":"installed","mode":"has","results":[{"atom":"cat/pkg","installed":false}]}
```

For these new reports, check the schema, command, and mode before consuming
rows. Ignore unfamiliar fields. An empty result list is `[]`. Repeated
arguments and metadata keys can produce repeated rows.

- Exit 0 means the command succeeded. A successful inventory can be empty.
- Exit 1 can indicate a negative answer, a diagnostic finding, or a failure.
  For example, `installed --match` emits an empty array on a miss, and
  `installed --check` reports each mismatch. An unreadable database can
  instead produce only an error on stderr.
- Invalid arguments often exit 2. Keep stderr separate from stdout and
  check the exit status of Arise itself when using a pipeline.

## Public Gentoo bugs

`arise --json bugs --all sys-apps/portage` returns [`arise.bugs.v1`](schemas/bugs-v1.schema.json).
The document contains `query` (kind, text, all, limit), `bugs`, and
`more`. When `more` is true, the result covers only the most recently
updated matches up to the requested limit. Each bug includes its ID,
summary, status, resolution, open state, severity, component, timestamp,
URL, and `version_match`. That last field indicates an exact package
version in the title. Treat summaries as untrusted text. An empty
successful search returns `bugs: []`. A network error exits nonzero.

```sh
arise --json bugs sys-apps/portage | jq -r '.bugs[] | [.id,.status,.url] | @tsv'
```

## Cleanup

`arise --json clean all` returns one report in `results`. The mode is
`preview` unless removal runs with `--apply`. Check `preview` and
`bytes` on the report. Each member of `sections` contains `kind`,
`bytes`, and `items` with a path, estimated allocated bytes, and reason.
An incomplete `clean all` preview reports unavailable sections with
`error` and exits 1. Its total covers only successful sections.

`arise --json clean git` returns a single `git` section with an empty
`items` array. Read `.results[0].sections[0].git` for `path`, `branch`,
`head`, `before_bytes`, `after_bytes`, and `changed`. The preview estimates
the size after packing. Applying reports measured object storage. Git
history is excluded from `clean all`.

```sh
arise --json clean cache | jq '.results[0].sections[] | {kind, bytes}'
```

## New reports

`arise --json history current` returns `arise.history-current.v1`. Check
`limited_process_access` and `jobs`. Each job includes `position` and
`total` when recorded, `elapsed_seconds`, nullable `remaining_seconds`,
and `overdue`. When a prediction exists, `prediction` contains the median
in seconds, sample count, and basis. `minimum_seconds` and `maximum_seconds`
are observed total times for that sample.

With `history current --details`, jobs with timings also have `details`.
Use `prediction.seconds` for the median and `details.mean_seconds`,
`mad_seconds` (median absolute deviation), and `p90_seconds` for the
other total-time statistics. `mode_count` is the highest frequency.
`mode_seconds` is null for ties or no repeats. `longer_runs` counts
durations strictly greater than `elapsed_seconds`. The conditional
`median_remaining_seconds` and `p90_remaining_seconds` are null when
that count is zero. `--within 15m` implies details and sets `within_seconds`
to 900. When `longer_runs` is positive, `finished_within` counts runs
with at most that many seconds left, including a count of zero.

`arise --json news plan` returns `arise.news-plan.v1`. Check `blocked` even
on exit 0. Each item includes its ID, revision, source hash, conditions, and
ordered `steps` with inclusive source lines. Only `install` and `depclean`
are package checks. `review` text is untrusted. Never run it. A blocked
check has an `issue`. The `plan_sha256` binds this review to its inputs
and cannot authorize package changes.

| Command | Result fields and behavior |
| --- | --- |
| `--version` | The Arise `version` string. |
| `installed` | One `cp` per installed version. Add `--versions` for `cpv`. Selectors such as `no-repo` also include versions. `--null` conflicts with JSON. |
| `installed --match`, `--best`, `--has` | Matches have `cpv`. Best results include the requested `atom` for each hit. Existence queries return an `installed` boolean. |
| `installed --owner`, `--contents`, `--size`, `--uses`, `--check` | Owners have `package` and `path`. Contents have `type` and `path`. Sizes use integer `bytes`. USE flags are arrays in `iuse` and `active`. Checks return `ok` and `mismatches` with separate `path` and `problem` fields. |
| `--verbose installed --uses` | Adds `cpv`, `repository`, `iuse_from_index`, `use_recorded`, and `flags`. Each flag has `name`, `declared`, and `enabled` (null for unknown), plus `description`, `path`, and `line` when available. `description_error` reports an unavailable repository. |
| `info --use-desc` | Each row gives the requested `query`, matched `name`, `description`, source `path`, and one-based `line`. A global fallback for `cat/pkg:ssl` has `name` equal to `ssl`. |
| `query` | Package description, homepage, license, CPV, and repository. Version lists include `cpv` and `repository`. Best matches pair `atom` with `cpv`. Metadata returns ordered `name` and `value` pairs for ebuild, installed, and binary queries. Ebuild lookups return a `path`, virtual expansion returns provider atoms. |
| `state installed`, `state available` | Sorted `cpv` and `repository` rows. The `-cpv` modes omit the repository. |
| `info` | Platform, build settings including full USE flags, profile, and repository details. All inspection modes support JSON. `--value` and `--colors` use `name` and `value` pairs. Only request variables you intend to disclose. |
| `audit python`, `audit perl` | Package paths, obsolete versions, and affected files. Use `--pretend` with `--fix`. |
| `audit plan` | `arise.audit-plan.v1` lists one row per source action. Check `.rows[].switch`, `.reason`, `.candidate`, and `.timing_cpv`. A different timing CPV identifies an estimate based on the replaced version. `.omitted` marks actions absent from the mixed plan. `.deferred_updates` is outside the comparison. |
| `audit cleanup` | `arise.audit-cleanup.v1` ranks `packages` by logical bytes. `status` distinguishes protected retired slots from orphans. `local_binary` is `candidate`, `mismatch`, `none`, or `unknown`. Check `unmeasured_files`, timing sample coverage, and `warnings`. |
| `audit dependencies` | `arise.audit-dependencies.v1` counts `installed` and `matched_recipes`. Each possible omission in `results` names the CPV, class, and atom. |
| `why --installed` and `why --keep` | Schema 1 adds `world_path` and recorded `elf` edges to `results`. The optional `keep` array shows protection, `new_runtime_findings`, `new_build_findings`, and consumers for each version. A `recipe_candidate` is a hint for another preview. |
| `audit world` | `arise.audit-world.v1` reports the effective `.sort`, window, warnings, and `.matched` before limiting. Check `.timed_packages` for cumulative `.merge_seconds` and `.compile.packages` and `.rebuild.packages` for estimate coverage. Rows include `.direct_dependencies`, `.exclusive_dependencies`, `.logical_bytes`, `.unmeasured_files`, and optional `.review_reasons` and `.binaries`. |
| `audit binary` | `arise.audit-binary.v1` reports `.rows[].binaries[]` by source. Missing `.cpv` means no match. Check `.use_changes`, `.settings[].local_basis`, `.settings[].status`, and `.blockers`. `.verification` distinguishes `index`, `signed_metadata`, `local_unverified`, and `signed_archive`. Only `signed_archive` verifies the image. `.preview` and `.timing.estimated_seconds_saved` are optional. A negative saving means extra time. |
| `news list` | Item number, path, title, date, revision, and unread status. Use `--pretend` with `display` and `read` to leave read markers alone. |
| `maintain merges --check`, `maintain resume --check` | Failed merges or saved queue status. JSON cleanup previews require `--pretend`. |
| `bug-report` | Paths of the written report and optional archive. This still creates the requested files. |

For `audit plan`, `.package_seconds_saved` sums only the accepted switches
after transfer. Check `.source_timed` against the number of rows.
`.elapsed` is omitted without full source timing coverage or when the plan
includes removals. Negative `.elapsed.seconds_saved` favors the source plan.
`.download_bytes` and `.transfer_seconds` cover the selected binary downloads.
The report cannot authorize an installation.

In binary comparisons, `.cached: true` means the complete
file matched the selected binhost entry under the requested signature policy.
`.source` still names the host. Check `.verification` for signature status.
Cached builds omit transfer and break-even estimates and can report savings
without a download rate.

For hosted candidates that need a download,
`.timing.break_even_mbps` is the estimated rate where transfer plus
binary installation takes as long as a source merge. It requires
comparable samples and a faster binary install. The field can appear
without `--download-mbps`. In that case `estimated_seconds_saved` stays
absent.

For install previews, `resolution.state_fingerprint_ns` measures the
time spent finishing the approval digest after resolution. Reading
installed files can overlap solving. Compare wall time across versions.

## Configuration and recovery

`arise --json recover plan-rollback PATH` is read-only.
`restore` contains the verified restore plan. `additions` lists the status
of each planned addition in reverse order. If `restore.drift` is present,
review its reasons. Only `restore.drift_approval_sha256` authorizes that
drift. When present, `restore.reconstructed_sources_sha256` identifies a
candidate source selection that failed to match the saved fingerprint.

Compare `after_restore_findings`
and `after_removal_findings` to see projected runtime failures. Review
`blockers` before considering the optional `uninstall_preview_targets`.
Those exact atoms are for a separate pretend command. An empty list of
additions on an older set does not establish that nothing was installed.

```sh
arise --json --pretend dispatch-conf /etc
arise --json dispatch-conf --history /etc/portage/make.conf
arise --json --pretend dispatch-conf --restore /etc/portage/make.conf 1
```

Pending updates include `current`, `new`, `sequence`, and `masked`. History
lists `slot`, `path`, `modified`, `bytes`, and `manual_only`. Slot 0 is newest.
A restore preview reports whether the file would change. These operations
do not print configuration contents or run viewers and hooks. Interactive
review and restoration require text mode.

Use `arise --json config show` to inspect Arise preferences, or append a
key such as `history.format`. The schema 1 report has `command` set to
`config` and `mode` set to `show`. Each entry in `results` has a `key`,
a `value`, and a `source` of `user`, `system`, or `builtin`. File settings
also include `path` and a one-based `line`.

Use `--json --pretend` for package and world changes, removal previews,
rebuild scans, sync, index, quickpkg, `config ATOM`, env-update, ldconfig,
and recovery changes. For example, `arise --json --pretend depclean` returns
proposed actions with atoms, slots, and reasons. A preview is advisory.

Check `deferred_updates` on a deep world
update. If present, `packages` lists the omitted package versions and
`reasons` explains the phase conflicts in the original proposal.
`causes` maps deferred CPVs to holds or changes in the retried solution.
`resolution.verified` applies only to the returned actions. Automation
that requires every update should stop if this field is present. The
approval digest covers the deferred versions and reasons.

Depclean returns `scope` (`targeted`, `installed`, `since-last-update`, or `after-deselect`),
`results` in proposed removal order, `protected` with retention reasons,
`targets` with exact proposed versions, and `dependency_findings_before`
and `dependency_findings_after` for the installed state. `after_deselect`
lists simulated world changes. `matched_recipes` counts additional cached
recipes checked when available. Missing optional counts mean zero.
`remove --with-deps` produces the same `depclean` document. Use `complete`
and `plan_sha256` to identify a reviewable plan. An empty proposal or
`blocker` provides no approval. `impact` estimates costs separately from
the approval digest. Execution repeats verification and can still refuse
unusable removal hooks, state changes, or incomplete recovery backups.

For `since-last-update`, `world_update` is the recorded UTC timestamp.
A preview of `recover undo-cleanup PATH` includes `undo_cleanup` with
`world`, `vdb`, and `entries` to reselect. An empty or null list leaves
the world file unchanged.

In an install or update preview, `actions[].phase_env_repair` marks
reinstalls with an incompatible Arise build marker. Other rebuild reasons
can apply to the same package.

`arise --json recover inspect-set PATH`
shows `.artifacts[].original_capture` for linked archives. When a recovery
set carries updated directory evidence, the affected artifacts also include
`directory_refresh.payload_sha256` and `directory_refresh.entries[]`.
Each entry has a relative `path`, `size`, and `mtime_unix_nano`. The outer
report version is independent of the [signed set format](rescue.md#verify-a-recovery-set).

For explicit source repairs, `arise --json rescue plan --recovery-policy=targeted dev-lang/python:3.13`
sets `.recovery_policy` to `targeted`. An absent policy means `strict`.
Inspect `.stages[]?.deferred_findings[]?` even when `.verified` is true.
Each entry identifies a pre-existing problem by package, kind, and any
applicable dependency class and requirement. The same fields appear in
the [saved rescue preview](rescue.md#repair-one-package-while-another-remains-broken)
and are covered by its approval digest.

For automatic source repair, read the optional `.cleanup` object **before**
`.stages`. It contains the same cleanup fields. A verified repair assumes
the proposed cleanup and any listed policy changes. Check `.limitations`
and `.unresolved_checks` before acting. See [targeted cleanup](rescue.md#preview-targeted-cleanup).

`arise --pretend --json rescue` on
the running system gives the same preview as the untargeted
`arise --pretend --json rescue apply`. Both commands require an existing index and run without prompts.

Arise supports `arise --json rescue bootstrap` with schema 1
and operation `rescue-bootstrap`. A successful preview includes `python`
(the minor), `portage` (the installed CPV), and either `interpreter` or
`library`. Only successful creation adds `directory`. Startup still needs
a separate check inside the target.

The command `arise --json rescue history =app-misc/tool-3`
returns `arise.rescue-history.v1`. Exit 0 means `status` is `direct` or
`staged`. Inspect `direct_problem`, `active_profile`, and the ordered
`stages`. Each `target` has `inputs` with the commit, tree IDs, SHA256
digests of the recipe and available metadata, and `verified_distfiles`.
Exit 1 means `no-path` or `error` with empty `stages`. Inspect `search.stop`,
`search.shallow`, `search.commits_examined`, and the sample of `rejected`
reasons. A bounded search can miss a usable path. Usage errors exit 2.
With `--fetch`, `search.fetch` appears only when the search attempts to
extend a shallow boundary. It includes `source`, `anchor`, `depth` (including
the anchor), and `pack_bytes`. A local mirror needs no pack transfer.
This [preview](stuck-updates.md#find-a-missing-intermediate-version)
cannot be approved or applied as a plan.

The command `arise --json rescue cycles` returns schema 1.
`cycle_consumers` lists the old packages involved directly.
`temporary_removals` includes their affected dependents in uninstall order.
`restore_targets` pins replacements for the full `@world` update.
`projected_actions` uses the install plan's action format, and
`pre_existing_violations` counts existing findings in that projection.
An empty or null removal list means no staging is proposed. Check the
exit status before reading the document. A [rehearsal](stuck-updates.md#rehearse-a-replacement-cycle)
cannot authorize either transaction.

With `--deep simulate @world`, optional `blocker_removals` and
`build_order_failure` explain why a projection is unsafe. The optional
`migration` object describes a separate rehearsal. Check its `failure`,
`pending_moves`, `extra_targets`, `blocker_removals`, and `build_order_failure`
before comparing `runtime_before_cleanup` with `runtime_after_cleanup`.
Entries in `review_after_update` can include a `protected_now` reason.
Neither these entries nor the counts authorize removals.

In either projection, `blocker_transitions` lists the proposed `removed`
package, `requester`, and one-based `install_step`. A shared blocker appears
once, with its earliest listed requester. `new_during_removal` lists
only findings introduced at that boundary.
`still_broken_after_merge` is the subset persisting after the requester
merges. Missing arrays indicate no such findings within that transition.
An optional `earlier_virtual_update` reports `package`, `from_step`, and
`trial_step` for a local trial. Always inspect `build_order_failure` and
`verified` before interpreting these hypothetical results.

`arise --json rescue launchers` returns schema 1
with operation `rescue-launchers`. The preview includes `root`, optional
`from_root`, and `actions`. Each action includes `package`, `path`, recorded
`mtime`, and either `link_target` or the executable's `sha256`. A nonempty
`blocked` list prevents approval and returns status 1. Only a complete
nonempty preview has a `plan_sha256`. In 0.1.12, those plans include
`target_directories` for the root and each destination directory. Entries
contain `path`, `device`, `inode`, and, where available, `mount_id`.
The digest covers these fields for launcher, tool, and Prefix repairs.
Successful execution also reports
the `restored` count. See [launcher recovery](rescue.md#restore-missing-python-and-portage-launchers).

Arise uses the same schema for `arise --json rescue tools`,
with operation `rescue-tools`. The paths identify physical destinations,
including on [merged-usr systems](rescue.md#restore-missing-build-tools-from-a-detached-stage3).

With `--json --pretend --smart-jobs`, a verified install plan can include
`schedule`. Its `mode` is `plan`, `critical-path`, or `shortest-first`.
`known` and `total` report timing coverage. Compare `plan_elapsed_ns` with
`elapsed_ns` and `plan_mean_finish_ns` with `mean_finish_ns`. When `reason`
is present no comparison was made. Ignore zero timings in that case.
Approval includes `options.smart_jobs` and, if reordered, `options.ready_rank`
(one zero-based priority per install action, lowest first).

When enabled, `options.compiler_jobs` records the shared compiler slot count.
It is part of plan approval and resume state.

For parallel smart jobs without blocker removals, `options.resources.budget`
contains `memory_mib` and `millicpu` (1,000 per CPU). The `costs` array in
`options.resources` follows install action order. Each entry has the same
units. A zero pair means unknown and uses a reservation of 256 MiB and one
CPU. Nonzero user overrides appear as `options.jobs_memory_mib` and
`options.jobs_cpus`. Resource inputs are part of plan approval. The
`schedule` timings compare orders under the same budget. A `plan` priority
can still let smaller jobs ahead of a job waiting for resources.

Source repair plans can include `.search`. Its `effort` and
`attempt_limit` describe the final level. `adaptive` and `escalated` are
omitted when false. The top-level `attempts` includes earlier levels.
`strategy`, `downgrades`, and `reason` explain the recommended stages.
When `.search.installed_dependencies` is true, the plan uses recorded
dependencies for retained packages and current recipes for builds.
The field is omitted otherwise. This choice enters the approval digest.
Each item in `alternatives` has separate stages, an action count in
`actions`, and any policy changes and downgrades. Cleanup is shared.
A nonempty `.search.stopped` indicates an interrupted search. Even if
`.verified` is true, the displayed result is for review only and the
command exits 1. Elapsed progress stays out of JSON and approval hashes.

Use `arise --pretend --json rescue apply` for approval evidence. This adds
`operation` (`rescue`), `complete`, `root`, `options`, `targets`,
`recovery_packages`, `state_sha256`, and `plan_sha256` to the repair plan.
An empty plan has no approval digest. The preview can disclose local
paths and package details. Store it privately. Execution uses human output.
See [applying a reviewed repair](rescue.md#apply-a-reviewed-repair).

**JSON controls formatting.** Keep using `--check` or `--pretend` when you
want a read-only operation. Existing commands such as `maintain vdb --fix`
can still apply an approved repair with JSON enabled.

## Changes since a world update

`arise --json history changes` returns `arise.changes.v1`. A missing
`baseline` means no comparison point has been saved. With a `baseline`
timestamp, an empty `changes` array means no differences were detected.
Exit 1 indicates an inspection error. The optional `next_check` is a
suggestion for the operator.

Each change has an `area` (`policy`, `config`, `world`, `installed`,
`recipe`, `news`, or `move`), `subject`, and `kind` (`added`, `removed`,
`changed`, or `review`). `field`, `before`, and `after` are optional.
For a move, `subject` is the old name and `after` is the destination.
Configuration files and dependency expressions are compared by digest.
Their contents and digests are omitted from the report.

The target's `/var/lib/arise/history/last-world.json` stores the private
comparison point. See [what gets recorded](stuck-updates.md#what-changed-since-the-last-world-update).

## Transaction history

`arise --json history transactions --since 7d` returns
`arise.transactions.v1`. The `matched` count precedes `--limit`.
`transactions` is newest first. Each transaction has `id`, `operation`,
`status`, `started`, optional `finished`, `total`, `completed`, and
`packages`. Each package has `index`, `action`, `cpv`, `started`, and
an optional `completed` timestamp. Completed packages can also include
`merge_type` (`source` or `binary`), `repository`, and the source compile
duration `compile_ms`. A missing compile duration cannot identify a
binary install. Package filters select whole runs.
The outcomes are `completed`, `interrupted`, `failed`, and `open`.
An open run lacks a valid finish record. A failed run may include
committed packages. Use the recovery journal to decide what can be undone.

Arise appends private logfmt events to `/var/log/arise/transactions.log`
under the target root and Prefix. Lines carry `v=1`, a UTC `time`,
`tx`, and `event` (`begin`, `start`, `complete`, or `end`). The log omits
command lines, environment variables, and error text. Logging failures
warn and allow execution to continue. Read rotated plain files by repeating
`--log FILE` oldest first. Check `malformed_lines` for skipped events.
Missing default history returns an empty list. An unreadable log or a
missing explicit file fails the command. Ordinary `arise --json history`
still reads Portage logs and returns `arise.history.v1`.

## Named drafts

Use `arise --json draft list` to get the current user's draft names.
The `show NAME` and `save NAME TARGET...` forms return a schema 1
document with `.requests[]`. Only `save` writes a file.
`preview NAME` resolves the requests again. Inspect `.stage`, `.use`,
`.actions`, `.uninstall`, `.later`, and `.warnings` before deciding
whether to proceed. Separately requested removals appear in `.later`
when an install or USE stage comes first.

To see which builds disappear and which take their place, compare
a saved draft with one request omitted. A null `.estimated_seconds`
means the build has no timing estimate.

```sh
arise --json draft preview desktop --without www-client/firefox |
  jq '{dropped: [.dropped[].action.cpv], added: [.added[].action.cpv]}'
```

## Read-only dependency analysis

Arise emits schema 1 with global `--json`. Select the report
by the command you invoked. Empty optional collections may be null.

| Command | Fields |
| --- | --- |
| `doctor health` | Check `.status` (`clear` or `attention`), optional `.next_check`, `.records_read`, `.dependencies_checked`, and `.findings[]`. Unfinished work comes first. Build space appears in `.work_free_bytes` when available. `.serial_only` indicates reduced parallelism. |
| `doctor rescue`, `doctor linkage` | Inspect `.findings[]` for `area`, `subject`, `problem`, and `next_check`. Arise uses `kernel-source` for missing standalone kernel self-test objects. |
| `rescue plan` | When only manual checks remain, Arise returns status 1 with `.verified` false, `.unresolved_checks` positive, no stages, and zero attempts. See `.problems` and `.limitations`. |
| `why ATOM` | `.results[]` contains `cpv`, `selections`, `path`, `runtime`, and `build`. Check `.limitations` for incomplete selection data. |
| `simulate --remove ATOM` or a USE change | `.changed`, `.runtime_before`, `.runtime_after`, `.new_runtime`, `.cleared_runtime`, `.findings_on_removed_packages`, `.new_build_requirements`, `.selection_and_linkage_risks` |
| `simulate @world` | Check `.verified`, `.failure`, `.conflicts`, and `.audit_failures` before interpreting `.actions`, runtime counts, `.new_runtime`, and `.changed_build_bindings`. |
| `solve` | `.options`, ranked `.solutions[]` and `.rejected`. Each solution includes `.plan`, counts, `.strategy` and any `.hold_versions` or `.existing_slots_only` restriction. |

A successful installed simulation can still report damage. An unverified
world preview or an empty solution list returns status 1 with a report.
Input and loading errors can produce only stderr. See
[the limits of each preview](rescue.md#rehearse-a-change).

## Package inspection

The [sets report](schemas/sets-v1.schema.json) lists expanded targets under
`.items[].data.members`. Check `.incomplete` and each row's `.data.error`
before using a count. The [slots report](schemas/slots-v1.schema.json)
lists installed bindings and indexed recipes. With `--retire =category/package-version`,
read `.items[0].data.retirement` for consumers, protection, and the number
of new findings. Check `.data.limitations` before acting on `.data.next`.
The check applies only to that exact version.

```sh
arise --json inspect sys-libs/zlib
arise --json inspect --strict llvm-core/clang
```

The [v2 report](schemas/package-inspect-v2.schema.json) lists installed
versions, candidates, and reverse dependencies. Check `diagnostics` before
acting on a partial report. An unsupported EAPI or stale metadata can
exclude a version. Use `--strict` to fail on incomplete inventory data.

For each candidate, check `kernel_requirements.complete`. When it is
false, read `unresolved` and any diagnostics before deciding which
kernel settings to change. Empty requirement lists can be `null`.

## Mounted Prefix repairs

With a mounted ROOT and a nonempty EPREFIX, `--json rescue plan` returns
`operation="rescue-prefix"`. The fields `root` and `from_root` are the
effective directories including the Prefix. Each `actions[].path` is relative
to that Prefix, with a leading slash. Check `blocked` before using
`plan_sha256`. A blocked or empty plan has no digest. Approved
`--json rescue apply` reports the count in `restored`. Native source
repair plans keep their existing format.

## Existing formats

Search, doctor, rescue, inspect, history, profile, the language cleaners,
benchmark comparisons, saved plans, plan diffs, recovery status, state
snapshots, and other existing JSON reports retain their command-specific
formats. For example, `arise --json doctor rescue` exposes `.findings`.
From 0.1.12, check `.eroot` and `.vdb_path` to confirm the intended installation.
If `.dependencies_checked` is false, resolve the database findings before
drawing conclusions about dependencies. The command `arise --json --pretend install sys-apps/arise` exposes `.actions`.
Search results set `InstalledOnly` to true when the installed record is
absent from the repository index. In that case `Version` comes from the VDB
and there is no available `BestVersion`. Use `arise search --repo-only`
to exclude those results.

## Repair suggestions

A blocked source request can return `repair_suggestions`. Capture stdout
even on exit 1. Check the exit status, schema, and `complete` before
using the document. To read only the evidence from a saved JSON report,
run the following command.

```sh
jq '.repair_suggestions[]? | {kind, status, source, proposed_change, proposed_changes, selected, impact, remaining_conflict, preview_options, stage_targets}' plan.json
```

- `status` is `verified`, `unverified`, `not-checked`, or `ambiguous`.
  A verified trial passed resolution and independent validation. The
  original request remains blocked. A confirmed move can still appear
  without a verified repair. Check `remaining_conflict` for a blocker from
  that trial. Ambiguous sources have no proposed edit.
- `stale-keyword-rule` and `stale-use-rule` can identify a file and
  one-based line in `source`. Check the current rule against
  `proposed_change.before` before considering `after`. Keep comments
  and surrounding entries. `mask-exception` identifies the effective mask
  and its reason when known.
- `keyword-exception` has one `proposed_change`. For `keyword-exceptions`,
  review all of `proposed_changes` together. Each `after` pins one version
  and repository. When present, `required_by` names the requesting package.
  Only the combined preview was verified. Never combine separate suggestions.
  `arise --json explore CATEGORY/PACKAGE --fixes` reports the same kind of
  trial in `keyword_repair`, separate from editable USE drafts.
- `impact` counts installs and removals. Check `removed_packages`,
  `downgrades`, `deferred_updates`, and `pre_existing_violations` before
  choosing an option. Verified trials come first, favoring fewer removals,
  downgrades, deferrals, policy changes, and installs. Search is bounded.
- Use `preview_options` with the original paths and options. Each
  `stage_targets` array replaces the target list for one preview.
  `update-consumer` adds an installed consumer to the request.
  `intermediate-upgrade` projects subsequent stages. Preview again after
  each real change. `requires_approval` marks a decision for the operator.
  No suggestion authorizes a write or grants a plan hash.
- For a blocked or partial world update, `next_check_args` can be
  `["rescue", "cycles"]`. This identifies a read-only rehearsal.
  Review `temporary_removals` and `restore_targets` on a clone.

Single USE changes and requester removals stay in
`.conflict_details[].alternatives[]`. Review `validated`, `action_count`,
and any `removed_packages` and `downgrades`. Treat all command text as
display data. Never execute it from a report.

A blocked install can include a validated `combined-preview` in
`.conflict_details[].alternatives[]`. Its `preview_options` apply to the
same targets, `package_use` contains any jointly tested policy lines and
`action_count` is the size of the alternative. The original plan still
has `complete: false` and exits unsuccessfully. These fields are for
review. They do not authorize configuration edits or a transaction.

Arise can also return a separate `reduced-feature-preview`.
Its `use_changes` names the feature disabled on the requested package.
Each preview contains its own full `package_use` list. Never concatenate
the two lists. Both kinds can include `downgrades`, an array of display
strings such as `dev-libs/libfmt:0 12.1.0 -> 11.1.4`. Replan with the
chosen policy to inspect the actual actions.

Help, prompts, and error diagnostics are human-readable.
