# Interactive resolution

Start with an administrator's question. Show what changes, what stays
blocked, and how to reproduce the result without the dashboard. See the
[explorer guide](../dashboard.md#try-the-read-only-plan-explorer) for
controls and the [punchlist](../../PUNCHLIST.md) for acceptance checks.

## Available previews

- **Can I disable an overlay?** [Compare a set update](../dashboard.md#compare-package-sets-slots-and-binaries)
  with and without the repository. Review pins and separate rebuild trials.
- **Will these versions coexist?** Check installed slots and subslot bindings
  with `arise slots CATEGORY/PACKAGE`. Preview an exact indexed version.
- **Can I retire this slot?** Inspect one installed version with
  `arise slots --retire =CATEGORY/PACKAGE-VERSION`. Review affected
  consumers, rebuild candidates, and remaining checks.
- **Would a binary help?** Compare local or hosted candidates with
  `arise audit plan --tui @system`. Check flags, timing, and missing evidence.

- **Would a profile change unblock my upgrade?** [Compare @world](../profile-inspection.md#preview-an-update-under-another-profile)
  with `profile plan`. Trace inherited defaults and local overrides with
  `profile why`. Both work without a dashboard.

- **Can I keep this feature?** Compare enabling the flag on a dependency
  with disabling the feature on its requester. Try compatible dependency
  edits together. Include REQUIRED_USE alternatives. A failed search
  should distinguish a search limit from a lack of eligible edits.
- **What would accepting testing buy me?** Compare KEYWORDS within a
  repository and slot. Try one exact version on the local architecture
  and show the resulting plan. Leave dependencies under existing policy.
- **Which flag is expensive?** [Preview a flag](../dashboard.md#preview-flag-costs)
  against the current draft. Check the build count, download size, and
  serial merge estimate. Keep unknown costs visible.
- **Can I fix several blockers at once?** [Compare USE fixes in Pending](../dashboard.md#resolve-conflicts-together)
  or run `arise draft preview NAME --fixes`. Inspect remaining conflicts and
  newly introduced ones. Try a verified option and recheck the entire queue.
- **What can I safely remove?** [Pin packages during depclean](../dashboard.md#keep-packages-during-a-cleanup-preview)
  to see which dependencies stay installed. Recheck with `--pretend` and
  one `--keep` per pinned version.

- **What keeps this installed?** [Trace consumers and prerequisites](../dashboard.md#follow-installed-dependencies).
- **Which draft should I keep?** [Compare fresh previews](../dashboard.md#compare-two-drafts) and review each build order.
- **Can I avoid building Rust?** [Search with build constraints](../dashboard.md#search-with-build-constraints) and check the feature costs.
- **Was that build unusually slow?** [Check earlier timings](../dashboard.md#investigate-a-slow-build) and compare binary candidates.

Keep trials in memory. Check each suggested fix against the full request
and independently validate the plan. Exclude removals, downgrades, and
deferred upgrades from suggested USE fixes. Show warnings and distinguish
a dropped build from an unmerge. Keep verification separate from approval.

## Deferred work after 0.1.11

| Question | Proposed interaction |
|---|---|
| Could I review a remote rescue? | Explore a read-only SSH session with explicit authentication, target identity, and a separate approval boundary for writes. |
| How much time and space would this save? | Compare installed space and the build critical path with the serial estimate. |
| Which other sets need support? | Check security and binary sets against frozen repositories. Extend the live set comparison to multiple profiles. Keep custom set classes outside the process. |
| Would switching packages save time? | Estimate annual savings for switches such as firefox-bin from observed merge history. |
| How do I get unstuck? | Compare rescue strategies by prerequisites, risks, verification, and rollback. Walk repository history to find intermediate versions, checking each step separately. |
| What changed before the breakage? | Put repository revisions, configuration changes, transactions, and health checks on one timeline. Mark gaps in the evidence. |

## Search and measurement

Let the operator set hard constraints such as keeping acceleration, x264,
and x265, avoiding another LLVM slot, or staying on stable keywords. Rank
verified candidates by the requested objective, such as the fewest edits
to unblock a world update, fewest builds, shortest estimated elapsed time,
or smallest footprint. Show tradeoffs and the search budget. A bounded
search cannot prove a global optimum.

Keep interactive and CLI/JSON previews on the same engine. Move portable
policy and graph algorithms into gentooling with reusable input and result
fixtures. Cancel superseded work and reject stale results. Aim for under
100 ms on common warmed edits. Measure median and tail latency on pinned
server and desktop inputs, including blocked plans. Track manual edits,
prompts, and interventions alongside time.
