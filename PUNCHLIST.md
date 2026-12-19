# Open work

See the [roadmap](ROADMAP.md) for proposed release themes and the
[rescue lab](docs/testing/RESCUE_LAB.md) for capturing a failing dependency check.

See the [release checklist](misc/RELEASE.md) for publication checks and
the [test reports](docs/audits/README.md) for reproducible results.

## Next fixes and validation

- [ ] **Refresh the performance evidence after this pass.** Recheck plan
  parity and recovery outcomes on pinned inputs, profile the slow cases,
  and measure improvements against the same baseline. Then re-record the
  synchronized, side-by-side terminal videos for Arise, emerge, and pkgcore.
  Verify the displayed commands, results, and elapsed times at each speed.

- [ ] **Rehearse [years of in-place upgrades](ROADMAP.md#long-lived-installations).**
  Use the [rescue lab](docs/testing/RESCUE_LAB.md) to keep a split-usr
  OpenRC guest and a merged-usr systemd guest across pinned snapshots.
  Include a package move, a profile migration, a protected configuration
  edit, and a gap between updates. Interrupt one upgrade and resume it.
  After each reboot, verify the intended world selections, effective USE
  settings, local edits, service data, and a representative workload.
  Repeat the preview on unchanged inputs and record any unexplained work,
  repeated decisions, or manual fixes.

- [ ] **Expand the [schema 2 guest rehearsal](docs/audits/USE_AND_REBOOT_2026-12-14.md#reboot-and-rollback).**
  Repeat the [95-action workload](docs/audits/STABILIZATION_0.0.67.md)
  with the new format, including service package changes. Check archive
  reuse, rollback and service health across reboots.

- [ ] **Build the [verified install previews](docs/audits/USE_AND_REBOOT_2026-12-14.md).**
  Check PySide, LibreOffice and Ceph on disposable roots. Measure the
  extra search time on large conflicts and test retained libfmt consumers.
  Preserve the explicit search-miss exit difference in comparisons.

- [ ] **N10 — Profile explanation queries and migration planning.** Expose Gentooling's
  assignment trace through targeted CLI queries and connect profile comparisons
  to dependency resolution and hashed plans.
  **Done when:** [explanations](docs/profile-inspection.md) identify inherited changes and overrides, and
  candidate-profile plans use isolated configuration with reproducible inputs.
  Advertised architecture matches alone do not establish migration safety.

- [ ] **S01 — Expand frozen Portage comparisons.** Extend the [frozen tests](docs/audits/FROZEN_WORLD_2026-12-11.md)
  to real profile migrations and larger retained consumer graphs. Rebuild the eight packages with reconstructed metadata from matching
  sources. Confirm LLVM 19 registers the expected targets and compiles C.
  **Done when:** every difference is explained or reduced to a regression,
  using [the comparator](internal/plancompare) and identical frozen inputs.

- [ ] **Complete the [frozen world update](docs/performance-results.md#planning-a-world-update).**
  The staged preview covers all 132 versions plus one plugin reinstall.
  The 14-package fixture passed all 27 phase checks. A separate
  [guest](docs/testing/RESCUE_LAB.md#rehearsing-an-eleven-package-removal)
  recovered from interrupted and complete removals. Run the full update
  with matching versions and policy on a disposable clone. Verify recovery
  after an interrupted rebuild, the Subversion environment, application
  startup, and the next world plan before recommending a live upgrade.

- [ ] **Search local Git history for a safe intermediate package.**
  Build a tiny Git fixture where upgrading from version 1 to 3 requires
  version 2, which exists only in an older commit. Limit search by commit
  count and time. Pin ebuilds, eclasses, profiles, and Manifest digests.
  **Done when** the preview explains both stages and their trust inputs,
  handles shallow history, refuses missing distfiles or an unsafe return
  path, and leaves the active checkout and target untouched.

- [ ] **Compile applicable news into operator-reviewed upgrade steps.**
  Cite the item ID, revision, and source lines for each recommendation.
  Parse an allowlist of package operations into structured arguments.
  Generate optional scripts from those operations with explicit error
  handling, state checks, and stops for manual review. Never run news text.
  **Done when** fixtures cover inapplicable or superseded guidance, quoting,
  shell substitutions, redirects, mixed manual steps, and changed state.
  Preview and export must leave installed packages and news read state intact.

- [ ] **S03 — Broaden transaction failures.** Extend real source/binary workers
  through config collisions, modified-file retention, unmerge and interruption.
  **Done when:** [executor](internal/executor) and [merge](internal/merge) tests
  verify payload, CONTENTS, VDB, world and journal state at each failure boundary.

- [ ] **S04 — Repeat the 12-package restore across a reboot.** The
  [server tests](docs/testing/TEST_LANES.md#small-server-world-update)
  covered protected edits, retries, and interrupted pruning in smaller
  sets. Repeat them together on the original workload.
  **Done when:** a second restore preserves local edits without duplicating
  pending updates, the retained set verifies after reboot, and dependency
  and ELF checks show no new findings.

- [ ] **S06 — Audit supported claims and diagnostics.** Cover ambiguous targets,
  retained packages, historical build dependencies and pre-existing failures.
  **Done when:** the [compatibility matrix](docs/compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
  matches command-level evidence and unsupported paths fail before mutation.

- [ ] **S07 — Expand performance budgets.** Extend the paired warm
  state and history checks in `scripts/compare-queries.py --check-rescue`
  to cold filesystem caches and tail latency. Automate regression checks for
  [incremental indexing](scripts/bench-index.py), CPU, memory and I/O.
  Recheck the
  7 ms versions, 12 ms installed-state and 8 ms filtered history targets.
  **Done when:** [benchmarks](BENCHMARK_MATRIX.md) retain machine-readable
  baselines, noise bands and explicit regression budgets.

## Compatibility and operations

- [ ] **Gentoo Hardened interoperability.** Compare the amd64 Hardened
  profiles with Portage and pkgcore using the same repository snapshot.
  Check inherited defaults, forced and masked USE flags, system packages,
  `PROFILE_IS_HARDENED` and the environment seen by ebuilds. Exercise a
  source upgrade, a binary replacement and recovery on disposable Hardened
  roots with and without enforcing SELinux. Record disagreements separately
  from the PMS file and directory label checks.

- [ ] **Gentoo Prefix.** Run a bootstrapped unprivileged Prefix through
  upgrades, protected configuration, unmerge, rollback and Portage handoff.
  Mounted roots support local binaries with matching offsets. Check native
  and cross-prefix tool lookup and relocation before enabling live merges.

- [ ] **N01 — Metadata and policy diversity.** Cover uncached overlays,
  repository/profile precedence, USE/keywords/licenses, environment and
  ROOT/SYSROOT/BROOT separation.
  **Done when:** a [configuration corpus](internal/portage) matches Portage and
  incomplete metadata cannot authorize execution.

- [ ] **N02 — Damaged-world repair.** Compute complete ordered repair closures,
  including alternate providers and retained slots.
  **Done when:** [resolver fixtures](internal/resolve) independently validate
  repairs or explain the full conflict without trial-and-error subsets.

- [ ] **N03 — Phase, fetch and binary lifecycle parity.** Extend signed preinst and postinst to
  setup and removal hooks with independently built environments and expand EAPI/environment, fetch integrity and cancellation cases.
  **Done when:** the [package corpus](misc/PACKAGE_FIXTURE_CORPUS.md) matches
  declared reference behavior, including lifecycle failures and source fallback.

- [ ] **N06 — Binary trust and dependency selection.** Extend the single
  signed Gentoo archive check to multiple builds and a real key rotation.
  Exercise source-free dependency closure on a fresh stage3.
  **Done when:** [binary installs](internal/rebuild/binpkg_test.go) select
  the correct build and dependency closure or fail before changing ROOT,
  the VDB or a usable cached instance.

- [ ] **N11 — Expand Python rescue.** Exercise the
  [six proposed bootstrap levels](ROADMAP.md#proposed-python-bootstrap-levels).
  Repeat the CPython 3.14.10 rescue with the full Gentoo Python ebuild
  and real reverse dependencies on a fresh stage3. Interrupt a multi-package
  rebuild across a target migration.
  Follow the [temporary launcher trials](docs/audits/BOOTSTRAP_2026-12-14.md)
  with permanent package repairs. Resolve the OpenSSH and OpenSSL build
  conflict and test the [blocker rehearsal](docs/audits/BOOTSTRAP_2026-12-14.md#blocker-replacement-rehearsal)
  in an isolated guest, including an interruption before merge. Validate a full
  update and rerun linkage and dependency checks before cleanup.
  **Done when:** the [rescue workflow](docs/rescue.md) resumes only its own
  transaction, validates the final interpreter and modules, and preserves
  local configuration, world selections and unrelated files.

- [ ] **N07 — Maintenance workflows.** Extend [targeted cleanup](docs/rescue.md#preview-targeted-cleanup)
  to custom sets and test unrestricted depclean, prune,
  autounmask writes, info, dispatch-conf, rebuilds and Perl recovery. Track Python under N11.
  **Done when:** each [workflow](docs/tool-equivalents.md) has reference,
  pretend, confirmation and interruption coverage before promotion.

- [ ] **N08 — Reduce measured repeated work.** Address indexing, graph memory,
  incremental sync and query costs only after profiling.
  **Done when:** [equivalent benchmarks](docs/performance-results.md) improve
  without moving cost into an unmeasured stage or weakening complexity limits.

- [ ] **N09 — Operational output.** Prioritize active recovery, explain estimate
  uncertainty, centralize color and keep parallel progress readable.
  **Done when:** [presentation contracts](docs/planning/README.md) cover
  redirected, no-color, empty, busy, error and recovery states.

## Deferred

- [ ] **S05 — Fresh-stage3 acceptance harness.** Use a disposable VM with normal
  UID/GID ownership and pinned repositories/caches; run update, interruption,
  resume, linkage and reboot checks.
  **Done when:** the [runbook](docs/fresh-stage3.md) reproduces a complete run
  with retained inputs and before/after state. Current single-UID fixtures do
  not satisfy this gate.

- [ ] **N04 — Filesystem snapshot rollback.** Certify Btrfs, OpenZFS and LVM
  separately, including capacity, topology, partial failure and reboot recovery.
  **Done when:** each [provider](docs/planning/FILESYSTEM_SNAPSHOT_ROLLBACK_PLAN.md)
  proves recovery on a disposable system; package journals remain distinct.

- [ ] **N05 — System construction.** Progress from system/world updates to
  empty-tree and stage1 construction only after S03–S05.
  **Done when:** each step from [stage3 maintenance](docs/fresh-stage3.md)
  through system construction has repeatable boot tests, verified package
  ordering, and a working static recovery tool.

- [ ] **L01 — Further library extraction.** Extract only for a concrete consumer.
  **Done when:** [public APIs](docs/library-roadmap.md) pass independent consumer
  contracts without CLI state; generic solver code stays separate from Gentoo policy.

- [ ] **L02 — Remote builds and images.** Start after S03–S05 and N06.
  **Done when:** [versioned artifacts](internal/binpkg) allow verified,
  reproducible construction and interrupted remote operations can resume.

- [ ] **L03 — Planning assistance.** Start after S01/S06.
  **Done when:** [diagnostics](docs/planning/DIAGNOSTIC_INTELLIGENCE_PLAN.md)
  provide inspectable provenance, pretend output and stale/conflicting-input tests.

- [ ] **L04 — musl certification.** Start after the glibc stabilization gates.
  **Done when:** a musl lane passes the same platform, phase, ELF,
  [preserved-library](internal/preserved) and recovery contracts.

- [ ] **L05 — Evaluate an optional terminal UI.** Compare a read-only
  Bubble Tea prototype with existing CLI output on long repair plans.
  **Done when:** the [design review](docs/planning/README.md) records
  usability, startup, binary size, offline build cost and a go/no-go decision.

## Closing work

Record source revision, commands, skips and limits in a scoped review. Run
required tests, vet, formatting and relevant race/schema/atomicity checks.
Keep synthetic, real-worker, reference and fresh-system evidence distinct.
Releases require offline artifact and ebuild validation plus published digest
verification; a deferred acceptance gate must remain explicitly unrun.
