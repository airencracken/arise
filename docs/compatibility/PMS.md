# Package Manager Specification

Arise executes EAPIs 7, 8, and 9. The [chapter review](PMS_REVIEW.md#review-prose-by-chapter)
covers all 2,732 recorded passages. See the [verified results](PMS_RESULTS.md)
and [packaging rehearsal](PMS_RESULTS.md#packaging-rehearsal).
Use the [Gentoo PMS](https://projects.gentoo.org/pms/) for the rules and the
[Portage compatibility matrix](PORTAGE_COMPATIBILITY_MATRIX.md) for CLI
behavior and known limitations.

[Replay the recorded test results](PMS_RESULTS.md) or
[browse the current test matrix](../../COMPATIBILITY.md#test-matrix).

## Release criteria

**Starting with 0.1.0**, each release requires a reviewed
audit against all three specifications.
[7](https://projects.gentoo.org/pms/7/pms.html),
[8](https://projects.gentoo.org/pms/8/pms.html), and
[9](https://projects.gentoo.org/pms/9/pms.html) each cover EAPIs, names,
versions, repository layout, profiles, ebuild syntax, variables,
dependencies, functions, eclasses, environment, commands, merges,
unmerges, and metadata caches.

Before publication, map every applicable package manager requirement to
its section and passing tests. Review exclusions with a reason and a
reference to the relevant version. An unreviewed requirement, missing
test, skipped prerequisite, or unresolved violation blocks publication.
`arise-release` checks the three test manifests, frozen specifications,
and guest results against the pinned source before publishing. Command parity, binhost trust,
rollback, and switching back to Portage need separate testing.

Browse [where the tools disagree](DIFFERENCES.md) and the
[review plan](PMS_REVIEW.md).

The [USE assertion audit](PMS_USE.md) covers selection, plan replay, recovery, and phase entry.
The [EAPI audit](PMS_EAPI.md) covers identifier handling, header extraction, and worker checks.
The [repository layout audit](PMS_TREE.md) covers discovery, mounted inspection, and installed slot changes.
The [command probes](DIFFERENCES.md#command-exit-status) compare child exit codes and pipeline failures.
The [profile comparison](DIFFERENCES.md#saved-profile-variables) checks group visibility in the staged image.
The [test target comparison](DIFFERENCES.md#recursive-make) shows how a failed submake can hide broken tests.
The [working directory comparison](DIFFERENCES.md#source-phase-directories) explains the retroactive EAPI 7 correction.
The [installed state audit](PMS_STATE.md) checks saved hooks after repository files disappear, binary installs change roots, and packages move.
The [phase environment audit](PMS_ENV.md) covers profile exports, eclass state, and child processes.
The [dependency comparison](DIFFERENCES.md#use-dependencies) shows how the three managers handle missing provider flags.
The [metadata comparison](PMS_RESULTS.md#ebuild-metadata) checks inherited declarations, runtime dependencies, and defined phases.
The [profile policy audit](PMS_PROFILE.md) checks parent EAPIs, system packages, and stable USE decisions.
The [profile stacking audit](PMS_STACK.md) covers the nine incremental variables and ordinary replacements.

## Which mode these results cover

The phase ordering results in this audit describe `--strictness=pms`.
**The default, `portage`, departs from PMS 8.1 and 9.2 in two cases**, and
only when the scheduler cannot find a complete order:

- A circular `RDEPEND` can be deferred in EAPIs 8 and 9, as well as 7.
- When a new package needs a new provider first, the old package's
  `pkg_prerm` and `pkg_postrm` can run after that provider is replaced. The
  plan warns about each affected package.

Both policies protect hooks from unmerges and unordered replacements, and
reject strong blocker overlap. Run `make test-strictness` on Gentoo to exercise both modes in
disposable roots.

Tests named `TestPMS...` check the full rules. Their `TestRelaxed...`
counterparts run the same dependency ordering and removal cases with the
default. A [randomized comparison](../../internal/resolve/strictness_test.go)
checks that the default finds a plan whenever `pms` does, in an order that
`pms` accepts. Everything outside plan ordering is the same in both modes.
See [plan strictness](../configuration-layout.md#plan-strictness) to choose one.

## Coverage by EAPI

Section numbers follow PMS 9 unless marked otherwise. In PMS 7 and 8,
license, keyword, and EAPI names appear in §§3.1.6–8. In PMS 7, look up
`RDEPEND` in §7.3.3, `REQUIRED_USE` in §8.2.7, `RESTRICT` in §8.2.8,
`PROPERTIES` in §8.2.9 and `SRC_URI` in §8.2.10.
The operators, blockers, slot, and USE rules in §§8.3.1–4 correspond to
PMS 7 §§8.2.6.1–4. Only PMS 9 defines the md5-dict format in §14.3.

| PMS section | EAPI 7 | EAPI 8 | EAPI 9 |
| --- | --- | --- | --- |
| 2.1, unknown EAPI | Candidate fallback, installed inventory, binary selection, moves, merge, and unmerge | Same | Same |
| 2.2–3 and 7.3.1, EAPI | Check the header before using the cache. Ignore unsupported EAPIs even with a matching digest | Same | Same |
| 3.1 and 7, [names](../../internal/walker/names_test.go) | Check category, package, and repository names. Re-evaluate the ebuild if cached SLOT, IUSE, KEYWORDS, or LICENSE is malformed | Same | Same |
| 3.1–2, [index limits](../../internal/ingest/long_names_test.go) | Preserve full names and versions across refreshes, prefix searches, and removal when a database key exceeds 65,000 bytes | Same | Same |
| 3.3, [version equality](../../internal/resolve/dependency_flags_test.go) | `--noreplace` skips `1.0` → `01.000-r00` and still allows an update to `1.0-r1` | Same | Same |
| 3.2–4, [versions](../../internal/ingest/ingest_test.go) | Long components and chained suffixes. Reject equivalent versions within one tree without changing the index | Same | Same |
| 4.1–3, layout | Linked categories, packages, ebuilds, and caches, ignored support files | Same | Same |
| 4.1 and 4.6, [repository lookup](../../internal/walker/names_test.go) | Keep categories and eclasses local to each checkout. If two trees claim a requested master name, report both paths | Same | Same |
| 4.1–4, [repository changes](../../internal/integration/tree_readers_test.go) | Compare the index, direct lookup, inspection, and preflight after a category, symlink, master EAPI, or cache entry changes | Same | Same |
| 4.4, repository profiles | Reject unsupported profile EAPIs, inherit named mirrors | Same | Same |
| 4.4 and 5.1, [repository masks](../../internal/repositoryquery/pms_visibility_test.go) | Respect repository masks and user exceptions without an active profile in source queries, binary selection, and resolution | Same | Same |
| 4.4.1, [advertised profiles](../../cmd/arise/profile_compare_test.go) | Preserve arbitrary status names, architecture, and source lines. Reject malformed and escaping paths even without an active profile | Same | Same |
| 4.4, system information | Installed versions selected by profiles/info_pkgs, including slots | Same | Same |
| 4.4.2, [named mirrors](../../internal/fetch/mirror_pms_test.go) | Inherit and override mirror groups. Append paths and try another supported endpoint after a digest mismatch | Same | Same |
| 4.4.3, [USE descriptions](../../cmd/arise/info_assets_test.go) | Look up global and package-specific descriptions in overlays and masters, including symlinks | Same | Same |
| 4.5, [license files](../../cmd/arise/info_assets_test.go) | Resolve batches through masters. Reject missing names, empty files, broken links, and special files without printing partial results | Same | Same |
| 4.5 and 7.3, [source builds](../../internal/executor/source_metadata_test.go) | Check all referenced files before a planned source phase, including inactive USE branches and alternatives | Same | Same |
| 4.4.4, package updates | Quarterly files, ordered moves, and versioned slot changes | All visible regular files | Same as 8 |
| 4.4 and 5.2.1–3, [profile selection](../../internal/portage/profile_root_test.go) | Follow links before resolving `..` and check the repository EAPI even without repos.conf | Same | Only the repository root supplies the EAPI default, even under a subdirectory named profiles |
| 5.2.1–2, [parents](../../internal/portage/profile_pms_test.go) | Depth first, repeated parents, unsupported EAPI refusal, and fallback to 0 | Same | Top-level EAPI 9 changes fallback to 9 |
| 5.2.3, [deprecation](../../cmd/arise/profile_test.go) | Selected profile only, including empty notices | Same | Same |
| 5.2.4–5, [profile files](../../internal/portage/profile_files_test.go) | Quoted newlines, continuations, ordered fragments, and exclusions | Same | Also stable defaults |
| 5.2.5, [inherited lists](../../internal/portage/profile_lists_test.go) | Apply repeated parents and directory fragments in order. Remove all earlier copies of an exact mask and retain the source of a later addition | Same | Same |
| 5.2.6–7, [system set](../../internal/search/sets_test.go) | Inherited entries and removals, version and slot limits, ignore legacy entries and Catalyst’s `packages.build` | Same | Same |
| 5.2.8–9, [package policy](../../internal/portage/profile_files_test.go) | Mask removal and ignoring `package.provided` in this layer | Same | Same |
| 5.2.10, [USE defaults](../../internal/portage/profile_pms_test.go) | Per-package defaults | Same | Also §5.2.11, `use.stable` and `package.use.stable` |
| [USE masks and forces](../../internal/portage/profile_pms_test.go) | §5.2.11, positive flag wins within a global file or package rule, later rules override earlier ones | Same | §5.2.12, same behavior |
| Algorithm 5.1, [two-layer decisions](../../internal/portage/profile_order_test.go) | All 65,536 two-layer patterns per restriction, with stable and testing keywords and two package versions | Same | Same |
| 5.3, [variables](../../internal/portage/profile_files_test.go) | Group changes, CONFIG_PROTECT removals, and environment expansion | Same | Same |
| 5.3.1–2, [profile stacking](../../internal/portage/profile_stacking_test.go) | Check substitutions for all nine incremental variables in Arise and Gentooling configuration and inspection | Same | Same |
| 5.2.12 and 5.3.2, [global USE](../../cmd/arise/info_assets_test.go) | Compare masked and re-enabled `split-usr`, forced flags, and USE_EXPAND through text and JSON queries | Same | Same |
| 6, shell setup | Bash 4.2 compatibility and failglob | Bash 5.0 compatibility and failglob | Bash 5.3 compatibility, failglob, and umask |
| 6, 7.3.1, and 11.1, [worker startup](../../internal/phaseproto/startup_test.go) | Ignore incoming EAPI, apply ENV_UNSET, and restore the shell compatibility level without exporting it | Same | Same |
| 11.2, [saved variables](../../internal/phaseproto/startup_test.go) | Resume with multiline scalars and arrays, exported and traced functions. Follow exports through [signed binary replacement](../../internal/rebuild/binary_order_test.go) | Same | Same |
| 7.4 and 10, [eclass variables](../../internal/phaseproto/profile_environment_test.go) | Nested ECLASS scope, INHERITED during sourcing, and short phase names | Same | Also check export attributes |
| 3.1.8 and 7.3.3, [keywords](../../internal/portage/keyword_policy_test.go) | Preserve named architectures alongside `-*`, check case and testing status | Same | Same |
| 5.2 and 7.3.3, [stable restrictions](../../internal/repositoryquery/pms_visibility_test.go) | Test all parent and child profile EAPI pairs with stable and testing acceptance | Same | Same |
| 7.1, [source plans](../../internal/executor/source_metadata_test.go) | Compare declarations before hooks, including with `--nodeps`. [Stop on changes](../../internal/rebuild/metadata_invariance_test.go) before recording the build | Same | Same |
| 7.3.4, [USE constraints](../../internal/repositoryquery/pms_visibility_test.go) | Reject undeclared flags, hide unsatisfied versions from queries, [search](../../internal/search/search_test.go), and [selection](../../internal/resolve/profile_keyword_test.go) | Same | Same |
| 7.3.4, [phase execution](../../internal/phaseproto/required_use_test.go) | Stop before the first hook, including pretend and nofetch. Check inherited and restored constraints | Same | Same |
| 7.3.4, [installed](../../internal/rebuild/required_use_test.go) and [binary packages](../../internal/rebuild/binpkg_test.go) | Check saved flags before installation and removal. Allow replacement without hooks when the saved function list proves both are absent | Same | Same |
| 7.3.5 and 9.1.14, [interactive packages](DIFFERENCES.md#interactive-source-packages) | Accept conditional and unconditional declarations. Reserve prompting for installed configuration | Same | Same |
| 7.3.5, [test properties](../../internal/phaseproto/policy_test.go) | Check live sources, conditional test permissions, and restricted tests | Same | Same |
| 7.3.7 and 14.2, [cache evaluation](../../internal/walker/cache_invariance_test.go) | Preserve empty and unset RDEPEND. Ignore stale positional caches and re-evaluate malformed expressions | Same | Same |
| 7.3.2 and 8.2, SRC_URI | Nested groups, disabled groups, renames, and ordered fallback URLs | Same | Same |
| 7.3.2 and 7.3.6, fetch restrictions | Reject selective prefixes | Allow `fetch+` and `mirror+` per URI | Same as 8 |
| 7.3.2, transfers | HTTP and anonymous passive FTP via loopback, HTTPS via test transport | Same | Same |
| 9.1.16 and 11, manual downloads | Default and custom `pkg_nofetch`, ordered `A` | Same | Same |
| 8.1, [dependency timing](../../internal/integration/phase_order_test.go) | Source build prerequisites, runtime prerequisites with a circular exception, post dependencies by batch end | Add IDEPEND and require runtime dependencies before pkg_preinst even in cycles | Same as 8 |
| 8.1 and 9.2, [removal hooks](../../internal/integration/departure_test.go) | Run both hooks with the old provider or a committed alternative on native and Prefix roots. Check that strongly blocked arrivals wait for removal | Same | Same |
| 8.2, groups | All 16 provider subsets for six package expressions, spacing, [frozen LICENSE choices](../../internal/planvalidate/license_audit_test.go), RESTRICT, and PROPERTIES. [All three REQUIRED_USE choice operators](../../internal/planadapter/use_choices_test.go) across 32 flag selections and eight expressions each | Same | Same |
| 8.3.4 and 11.1.1, USE dependencies | [Source and installed plans](../../cmd/arise/effective_iuse_test.go), disabled implicit flags, defaults, and [empty or absent declarations](../../internal/planadapter/effective_iuse_test.go) | Same | Same |
| 8.3, package atoms | [Slot and USE order, wildcard operands](../../internal/depstring/atom_grammar_test.go), and [source versus binary plans](../../internal/planvalidate/atom_grammar_test.go), including disabled branches | Same | Same |
| 8.3.1–2, operators and blockers | [Inclusive and exclusive bounds, equality, revisions, and wildcards](../../internal/resolve/dependency_flags_test.go), weak self-blocks, and blocked alternatives | Same | Same |
| 8.1 and 8.2, simultaneous removals | [All six orders for 125 three-package graphs](../../internal/planadapter/departure_test.go), [alternative providers and cycles](../../internal/resolve/departure_test.go), [native and Prefix hooks](../../internal/integration/departure_test.go) | Same | Same |
| 8.1 and 8.3.2, strong blockers | Build and merge timing, in-place conflicts, and [four parallel jobs](../../internal/planadapter/departure_test.go) with all 24 display orders, 64 sets of waits, and four dependency expressions | Also IDEPEND | Same as 8 |
| 8.3.3, slot operators | [Active bindings](../../internal/rebuild/prefix_test.go), implicit sub-slots, and [parallel upgrades](../../internal/planadapter/slot_barrier_test.go) | Also IDEPEND | Also IDEPEND |
| 8.3.1, version operators | Equivalent numeric components across masks, keywords, installed, and binary queries | Same | Same |
| 8.2.2 and 8.3.4, USE dependencies | Flag declarations in source dependencies, conditional and equality matching | Same | Same |
| 8 and 11, Prefix dependency roots | SYSROOT plus EPREFIX | Three SYSROOT cases | Three SYSROOT cases |
| 11, package identity | Prefix builds with explicit, zero-padded, and 36-digit revisions | Same | Same |
| 5.3.2 and 11.1, [profile environment](../../internal/phaseproto/profile_environment_test.go) | Profile controls exported, ENV_UNSET filtering, case-sensitive USE projection | Same | Controls stay in the shell, ordinary defaults reach child processes |
| 9.2 and 11.1, [binary lifecycle](#check-a-binary-replacement) | Build-only and signed installs, upgrade, downgrade, reinstall, and two predecessors | Same | Same |
| 11.1.2, replacements | Old USE, revision, [two predecessors](#check-a-slot-change), and hook order | Same | Same |
| 11.1.3–4 and 12, installation paths | Staging and hooks | Also relative dosym | Also relative dosym |
| 9 and 11, [default phases](../../internal/phaseproto/protocol_test.go) | Run the default build, install, and removal functions with an empty source tree | Same | Same |
| 9.1, [installed state](PMS_STATE.md) | Saved info and config, removal during source and signed binary upgrades | Same | Same |
| 9.1.1, [working directories](../../internal/phaseproto/pms_phase_defaults_test.go) | Unpack in WORKDIR, use S for later source phases, check the conditional fallback | Also start package hooks in a dedicated empty directory | Same as 8 |
| 7.3.6 and 9.1.8, [restricted tests](../../internal/rebuild/rebuild_test.go) | Skip restricted tests | Allow a declared network exception | Also allow a declared privilege exception |
| 9.1.8, [default tests](../../internal/phaseproto/pms_phase_defaults_test.go) | Prefer check, then test. Fail on broken prerequisites and failing recipes | Same | Same |
| 8.1 and 9.1.14, installed configuration | [Check runtime and post dependencies](../../internal/rebuild/phase_names_test.go) before dispatch, [allow prompts](../../cmd/arise/config_phase_test.go) only in [standalone pkg_config](../../internal/phaseproto/config_console_test.go) | Same | Same |
| 9.1.14–15, [optional hooks](../../internal/phaseproto/pms_phase_defaults_test.go) | No action when pkg_config or pkg_info is absent | Same | Same |
| 9.1.3–10, [default build](../../internal/phaseproto/default_build_test.go) | Preserve setup state, run configure, make, and check, then stage the program and docs. Stop on failure | Same | Same |
| 9.1.5, default patching | Options in PATCHES | Leading dash in filename | Leading dash in filename |
| 10.1–2, nested eclasses | Accumulate dependency fields, IUSE, and REQUIRED_USE | Also RESTRICT and PROPERTIES | Same as 8 |
| 10.1–3, [repeated inheritance](../../internal/phaseproto/eclass_exports_test.go) | Source each request in order. Check the last phase export, ebuild overrides, and saved environments | Same | Same |
| 9.1.13, 11.1.1 and 11.2, installed state | Implicit flags and [legacy post-removal hooks](../../internal/rebuild/required_use_test.go) on removal and replacement | Same | Same |
| 11.3, stable package state | [Phase exclusion](../../internal/rebuild/exclusivity_test.go) and [parallel installs](../../internal/executor/exclusivity_test.go) | Same | Same |
| 11.1 and 12.1.1, [build environment](../../internal/phaseproto/build_environment_test.go) | Verify the build host’s GNU tool versions, child search path, writable temporary storage, and locale after profile filtering and snapshot restore | Same | Same |
| 12.1.1, [system commands](../../internal/phaseproto/command_scope_test.go) | Run Bash builtins, sed, patch, and a NUL-delimited find and xargs pipeline inside src_unpack | Same | Same |
| 12.2, [dependency commands](../../internal/integration/phase_order_test.go) | Install an RDEPEND tool and invoke it under EROOT in pkg_preinst and pkg_postinst | Same | Same |
| 12.3.1, [nonfatal](../../internal/phaseproto/output_commands_test.go) | Check arguments and exit codes for both forms, including executable names starting with a dash | Same | Same |
| 12.3.2, [banned commands](../../internal/phaseproto/pms_test.go) | Check all six bans stop the current phase, snapshot, and next phase | Also useq, hasq, hasv | Also assert, domo |
| 12.3.3, [sandbox commands](../../internal/phaseproto/sandbox_commands_test.go) | Check real reads and writes with addread, addwrite, adddeny, and addpredict against denied controls | Same | Same |
| 12.3.4, package queries | Check three roots and match package names and root options exactly even with `nocasematch` | Same | Same |
| 12.3.5, [output](../../internal/phaseproto/output_commands_test.go) | Check message classes, escapes, partial lines, redirection, and eend status | Same | Also require shell functions callable in global scope |
| 12.3.6, [errors](../../internal/phaseproto/error_commands_test.go) | Abort on subshell failures, preserve nonfatal status, and check the entire pipeline with assert | Same | Check the last nonzero status and verbose output from pipestatus |
| 12.3.7, [patches](../../internal/phaseproto/pms_phase_defaults_test.go) | Sort directory entries, follow linked patches, preserve patch failure status, and avoid replaying a partially applied user patch set after a nonfatal failure | Same | Same |
| 12.3.1 and 12.3.8–9, [external commands](../../internal/phaseproto/external_commands_test.go) | Run emake and install helpers through xargs. Exercise both forms of nonfatal and restored install options | Same | Pass private command state without exporting ED or PF. Exclude domo |
| 12.3.8, [build commands](../../internal/phaseproto/build_commands_test.go) | Check native, Prefix, and cross configure arguments, make options, and failures | Also test datarootdir and static library detection | Same as 8 |
| 12.3.15, [get_libdir](../../internal/phaseproto/library_layout_test.go) | Check unset, empty, and nested ABI directories through configure and installation | Same | Same |
| 12.3.9–10, [install commands](../../internal/phaseproto/install_commands_test.go) | Check symlinks, modes, manual languages, redirected input, and destination changes. Reject dosym -r | Compare dosym -r with listing 12.2 in native and Prefix images | Same as 8 |
| 12.3.1 and 12.3.9–10, [install failures](../../internal/phaseproto/install_failure_test.go) | Check recovery under nonfatal and immediate abort on the same failure for 35 helpers | Same | 34 helpers because domo is banned |
| 12.3.10, [destinations](../../internal/phaseproto/staging_test.go) | Create directories immediately. Apply insopts to doconfd, doenvd, and doheader and exeopts to doinitd | Use fixed modes for those four helpers | Same as 8 |
| 12.3.11, [staging](../../internal/phaseproto/staging_test.go) | Check phase limits, overlapping paths, links, compression, and selective stripping under Prefix | Same | Same |
| 12.3.12–13, [USE and list helpers](../../internal/phaseproto/list_version_test.go) | Check exact words, case, and temporary USE changes. Check undeclared flags, argument counts, and single argument usev | Also alternate output | Same as 8 |
| 12.3.15, [unpack](../../internal/phaseproto/unpack_test.go) | Check paths, archive members, modes, and failure handling. Exercise 7z, RAR, and LHA command selection with stand-ins | Skip those legacy extensions | Same as 8 |
| 12.3.15, [unpack and einstalldocs](../../internal/phaseproto/misc_commands_test.go) | Check input order, output links, nonfatal failures, DOCS defaults, arrays, globs, and docinto restoration | Same | Same |
| 12.3.15–16, shell helpers | Check quiet global and phase calls and trace argument forwarding in a phase. No edo | Same | Check edo arguments, stderr, fatal, and nonfatal failures |
| 12.3.17, [reserved names](../../internal/phaseproto/command_scope_test.go) | Check that readonly ebuild globals leave event delivery, package queries, USE helpers, and failure status intact | Same | Same |
| 3.3 and 12.3.14, [versions](../../internal/phaseproto/list_version_test.go) | Test decimal indices, empty slices, overlapping replacements, and large numbers | Same | Also check ver_replacing with a custom field separator |
| 13.1, 13.2.2 and 13.6, [image checks](../../internal/merge/image_boundary_test.go) | Keep empty directories until the last owner leaves. Reject staged pipes and sockets before installation, including in Prefix | Same | Same |
| 13.2–3, files and directories | [Directory links, modes, ownership, and SELinux](#check-installed-files), CONFIG_PROTECT, mtimes with gzip, bzip2, xz, and zstd | Same | Same |
| 13.4.1, symlinks | Strip only the literal image prefix | Same | Targets unchanged |
| 13.5, hard links | Preserve links where possible. Copy contents, mode, and mtime across filesystems | Same | Same |
| 14, repository cache | Deleted source, changed ebuild, and indirect eclasses | Same | Same |
| Complete requirements audit | Open | Open | Open |

### Installed and cached package names

[Installed inventory](../../internal/vdb/eapi_test.go) accepts a package
name ending in a hyphen, such as `cat/pkg--1`, and rejects dotted names
and names ending in a version. The full inventory reports malformed
records. Read-only listings skip them.

For [inspection](../../internal/packageinspect/eapi_test.go), the same
flag can appear in both eclass and ebuild IUSE. The report gives one
decision per flag. Arise keeps the last explicit default and applies
user overrides. Bare declarations preserve any earlier default.

### Unknown EAPIs

[EAPI names](../../internal/eapi/eapi_test.go) match exactly. For example,
`09` does not select the EAPI 9 worker. Arise can read legacy dialects
0 through 6 for inspection. It runs phases for 7, 8, and 9.

* [Repository tests](../../internal/resolve/unknown_eapi_test.go) check
  that an unknown version cannot supply dependencies or displace a usable one.
* [Inventory tests](../../internal/vdb/eapi_test.go) check the original
  identifier before accepting installed metadata. Listings omit unknown
  records. Diagnostics report the path and resolution stops to avoid
  treating an installed package as absent. This also applies when a broken
  `SLOT`, repository name, or build counter would otherwise hide the EAPI
  error. Healthy records remain available to `arise doctor vdb`.
* [Archive tests](../../internal/binpkg/unknown_eapi_test.go) cover GPKG
  and XPAK. [Predecessor](../../internal/rebuild/unknown_eapi_test.go)
  and [transaction tests](../../internal/merge/unknown_eapi_test.go)
  check that malformed identifiers cannot authorize removal hooks or
  replacement of installed files.

An [exact diagnostic query](../../internal/repositoryquery/query_test.go)
can report an unknown identifier without using its dependencies, slot, or
USE metadata. For example, `arise query --metadata=EAPI =cat/pkg-2`
can explain why a package was omitted. Normal index lookups, file ownership,
offline ebuild selection, and missing IUSE recovery skip unknown EAPIs.
An omitted EAPI in a legacy installed record still defaults to 0.

#### Where an unknown EAPI changes a decision

The [PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-120002.1),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-120002.1), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-120002.1)
rules in §2.1 apply to each package version. A different version with a
recognized identifier remains eligible.

| Path | Expected result | Regression |
| --- | --- | --- |
| Package inspection | Exclude unsupported consumers and module owners. Check the selected cache against the ebuild header, source digest, and inherited eclasses before reporting visibility. | [Inspection tests](../../internal/packageinspect/eapi_test.go) |
| Search | Skip unknown EAPIs when expanding versions or reading installed metadata. A known header alone can identify a source version. Only a verified cache supplies its flags and visibility. | [Version and VDB cases](../../internal/search/eapi_test.go), [cache opens and master eclasses](../../internal/walker/versions_linux_test.go) |
| World maintenance | Keep the selection if an unknown EAPI or unverified cache prevents a decision. Report `unverified` separately from safe repairs. A verified visible sibling can satisfy the selection. | [World cases](../../internal/worldmaint/eapi_test.go), [repair plans](../../cmd/arise/maintain_test.go) |
| Installed listings and phase queries | Omit the version. The live query and precomputed `best_version` agree in ROOT, SYSROOT, and BROOT. | [Text and JSON](../../cmd/arise/installed_eapi_test.go), [worker](../../internal/rebuild/query_eapi_test.go) |
| Matching with slot, repository, or USE constraints | Check EAPI before opening other metadata. | [File open events](../../internal/installedquery/eapi_linux_test.go) |
| Collision checks and unmerge | Stop if shared ownership cannot be established. Keep the original files and VDB record. | [Ownership](../../internal/merge/unknown_eapi_test.go) |
| ELF linkage, Python, and Perl | Report the affected record before suggesting repairs from an incomplete scan. | [ELF](../../internal/preserved/eapi_test.go), [cleaners](../../internal/audit/eapi_test.go) |
| Recovery | Verify the captured EAPI against the manifest. Reject an unknown predecessor or addition before recording a receipt. | [Captured identity](../../internal/binpkg/recovery_manifest_test.go), [rollback](../../internal/recoveryset/rollback_test.go) |
| Repository repair | Compare the actual ebuild header with the installed and cached identifiers before planning and again under the VDB lock, even if the cache fingerprint matches. | [Repair approval](../../internal/vdbrepair/eapi_test.go) |
| XPAK | Reject unknown EAPIs in both the standard and legacy formats before extracting files. | [Extract and read metadata](../../internal/binpkg/extraction_eapi_test.go) |

These are selected paths. The audit of all metadata readers and EAPI
comparisons remains open.

### Identity requirements and portable tests

Run these commands from an Arise checkout next to a Gentooling checkout
that includes `cmd/pmscheck`. They use no live system state.

```sh
go build -o ./arise-pms-adapter ./cmd/arise-pms-adapter
(cd ../gentooling && go run ./cmd/pmscheck -- ../arise/arise-pms-adapter)
(cd ../gentooling && go run ./cmd/pmscheck -eapi 8 -op use-match -- ../arise/arise-pms-adapter)
(cd ../gentooling && go run ./cmd/pmscheck -export) > pms.jsonl
```

The [adapter](../../cmd/arise-pms-adapter/main.go) answers requests in
JSON Lines. Another manager can use the same input and expected answers.
The shared cases count separately for each applicable edition. They
supplement the required Arise suite. Filter by `-eapi` or `-op` to
implement one operation at a time. Exported cases include the expected
answer and section. Live adapters receive only the question.

| Rule under review | Evidence and scope |
|---|---|
| 2.1, unknown identifiers cannot supply package metadata | [Index tests](../../internal/ingest/eapi_test.go) exercise single and bulk readers, secondary indexes, old schemas, and EAPI transitions. [Offline tests](../../internal/packagequery/eapi_test.go) keep the known version usable. |
| 2.1–2.3, support requires exact equality | [Feature tests](../../internal/eapi/eapi_test.go) and [header tests](../../internal/ebuild/ebuild_test.go) separate spelling, recognition, and worker support. Reserved identifiers confer no capabilities. |
| 3.1, name alphabets and length | The portable suite checks every ASCII byte at the beginning, middle, and end of a name. It also tries 65,537-character names. The EAPI name test checks syntax only. The eclass grammar applies to PMS 9. |
| 3.2–3.3, component syntax and order | [Version tests](../../internal/atom/atom_test.go) cover optional letters, zero-prefixed components, chained suffixes, missing revisions, and large integers. [Shell tests](../../internal/phaseproto/command_scope_test.go) exercise version functions with read-only package globals. |
| 3.4, equal versions in one repository | [Index reconciliation](../../internal/ingest/ingest_test.go) checks equal spellings before publication and keeps distinct repository trees separate. |
| 8.3.3, slot and subslot | `source-atom` distinguishes `:2=` in source from `:2/2=` saved after installation. `slot-match` checks ten constraints against five provider slots. |
| 8.3.4, USE dependencies | `use-match` checks six forms alone and in every ordered pair on one or two flags. [Resolver tests](../../internal/resolve/dependency_flags_test.go) also check which version can be repaired. |

The checks above exercise specific readers and boundary values. They do
not establish that every consumer handles unknown EAPIs or that every
storage and execution path supports unrestricted input lengths.

### Check a proposed USE repair

For `cat/lib[x,-y]`, enabling `x` cannot repair a version missing `y`.
Arise can suggest a version declaring both flags instead. With
`cat/lib[x,-y(-)]` the default allows the version missing `y`. A repair
must satisfy every requirement and respect exclusions, masks, forced
flags, and `REQUIRED_USE`.

For `cat/lib[x?]` with `x` disabled on the requester, Arise treats the
condition as inactive. If the library omits `x` entirely, Portage 3.0.82.2's
atom matcher rejects this case. Conversely, pkgcore 0.12.47's matcher
accepted `cat/lib[-x]` on a library without `x`. Use an explicit default
such as `[-x(-)]` if a missing flag should count as disabled.

Run `go test ./internal/resolve -run '^TestPMSProvider' -count=1` to
exercise both read-only rescue queries and proposed changes. For a
cross-manager check, use `-op use-match` with Gentooling's
`cmd/pmscheck/reference.py` and either `portage` or `pkgcore`.
That comparison covers the libraries' matching APIs. Resolver decisions
and actual merges need separate tests.

### Inspect a damaged profile selection

If `make.profile` is missing, Arise still checks repository masks, license
groups, and user exceptions. It leaves profile-specific defaults unset.
A broken link or unreadable selected profile stops normal configuration
loading. Inspect the [advertised profiles](../profile-inspection.md)
before choosing a replacement.

```sh
arise --portage-config-root /mnt/gentoo/etc/portage profile list --all
```

### Compare profile decisions

A keyword can admit a version while its USE constraints still rule it out.
The [comparison](../../internal/repositoryquery/profile_live_test.go)
checks those decisions separately, including versions hidden by keywords.

| Profile under `default/linux/` | Arise vs Portage | Arise vs pkgcore keywords | Arise vs pkgcore `REQUIRED_USE` | pkgcore vs Portage with identical USE |
| --- | ---: | ---: | ---: | ---: |
| `amd64/23.0/split-usr/desktop` with local settings | 0 | 0 | 95 | 0 |
| `amd64/23.0` accepting `~amd64` | 0 | 0 | 96 | 0 |
| `arm64/23.0` | 0 | 0 | 95 | 0 |
| `x86/23.0/i686` | 0 | 0 | 95 | 0 |

Numbers count differences per profile. The Portage column covers keyword
acceptance, stable status, and `REQUIRED_USE`. The pkgcore comparison checks
keyword acceptance and evaluates constraints twice, first with pkgcore’s
flags and then with Portage’s. For example, `app-benchmarks/wrk-4.2.0`
suggests `+lua_single_target_luajit`. Arise and Portage enabled it on the
desktop profile. pkgcore did not. All three agreed on the constraint
when the flag was enabled. PMS §7.3 permits different default choices.

Each run used Portage 3.0.82.2, pkgcore 0.12.47, and the same September 8,
2026 snapshot of Gentoo, GURU, arise-overlay, and mndz. Counts cover
available md5-cache entries, including masked versions.

| EAPI | Versions per profile | With `REQUIRED_USE` |
| --- | ---: | ---: |
| 7 | 2,948 | 138 |
| 8 | 33,497 | 11,460 |
| 9 | 581 | 29 |
| Total | 37,026 | 11,627 |

A December 15, 2026 run on the live amd64 desktop profile checked
37,522 cached versions, including 12,001 with `REQUIRED_USE`. Arise and
Portage agreed on all three decisions. pkgcore agreed on keywords and
differed on 108 constraints with its own USE defaults. All 108 agreed
when given the same flags. Two repositories lacked an md5-cache and
were excluded. The [profile catalog](../profile-inspection.md) also
matched pkgcore on all 490 Gentoo entries, including deprecation markers.

Run on trusted configuration with Python 3.14 and the named managers installed.

```bash
make test-live-profile
make compare-profiles
ARISE_PROFILE_ROOT=/mnt/gentoo make compare-profiles
```

The root contains `etc/portage`. Repository paths and profile links must
resolve from the host. Both targets fail for missing EAPI samples or a
Portage difference. The second reports pkgcore differences for review.
These runs exercise metadata and policy on one host. They do not verify
cache freshness, package builds on the target CPUs, or complete update plans.

### Compare inspection with repository queries

Run `make test-live-inspection` or
`ARISE_PROFILE_ROOT=/mnt/gentoo make test-live-inspection` to compare how
`arise inspect` and repository queries evaluate `REQUIRED_USE`. The check
includes keyword-masked versions and requires samples for EAPIs 7, 8, and 9.
It reads the configured metadata caches, reporting repositories without a
cache. Run `make compare-profiles` on the same root to compare the query
decisions with Portage and pkgcore.

### Live comparisons

Run `make test-live-sets` on a trusted Gentoo host with Python 3.14
and Portage. It builds a temporary index and compares all repository
versions returned by `arise search --system --versions --repo-only`
and `arise search --world --versions --repo-only` with Portage.
It also compares `--installed` versions with Portage’s VDB matches.
Arise uses the active system set and selected world file. Additional
Portage sets can produce differences. This check measures membership,
not upgrade choices.

For example, when you accept
`~amd64` for a package keyworded `amd64`, its stable-only USE
restrictions no longer apply. EAPI 9 profiles can set defaults in
`use.stable` and `package.use.stable`.

The [profile directory tests](../../internal/portage/profile_files_test.go)
check filename ordering, hidden entries, and subdirectories. The resolver,
profile inspector, and profile comparison read the same fragments.
The [installed state tests](../../internal/rebuild/pms_iuse_test.go)
change the profile after a Prefix build. Removal hooks must still see the
original enabled flags, disabled implicit flags, and saved package variables.

The [shell tests](../../internal/phaseproto/pms_shell_test.go) check
unmatched globs in global scope, reset the file creation mask between
phases, and apply real patches. To repeat the same worker checks on
the actual minimum shell versions, see [alternate environments](#compare-alternate-environments).

The [worker cases](../../internal/phaseproto/pms_test.go)
and [phase fixtures](../../internal/phaseproto/protocol_test.go) cover
the behaviors named in the table. Review the rest of each section
independently. For example, the query fixture asks about the same package
in ROOT, SYSROOT, and BROOT. The output fixture checks that diagnostics
cannot become build arguments inside a command substitution.

The [build root tests](../../cmd/arise/build_roots_test.go) resolve a
host tool and a separate SDK library for each EAPI, then replay the
independent audit from JSON. They check that installing the tool only on
the target cannot satisfy a host requirement. Changing the host database
invalidates plan approval.

The [phase lock tests](../../internal/oplock/phases_test.go) cover Arise
workers and processes sharing any target, host, or SDK database, including
aliased paths and missing directories. A [source install](../../internal/rebuild/exclusivity_test.go)
holds these locks from before `pkg_setup` through `pkg_postinst`.
Build-only jobs with default setup can share them. Arise takes Portage’s
VDB lock on the target at mutation time. Avoid running emerge in any of
these roots during an Arise build. It does not take Arise’s phase locks.

The [Prefix cases](../../internal/rebuild/prefix_test.go) check a disposable
root, including configure arguments, staged files, installed paths, and a
removal hook. [Signed binary installs](../../internal/rebuild/binary_order_test.go)
check ED and EROOT after the source ebuild is gone. Each EAPI also runs
an upgrade, reinstall, and downgrade with saved removal hooks.
[Merge tests](../../internal/merge/prefix_test.go) check parent permissions,
protected settings, redirected paths, and rollback. Separate [Portage
fixtures](../../internal/rebuild/binpkg_test.go) create native and Prefix
GPKGs in eight compression modes. The [handoff test](../../COMPATIBILITY.md#test-a-prefix-upgrade)
checks GPKG upgrades and saved `pkg_config` hooks with a Prefix build
of Portage. A full installation
on a bootstrapped Gentoo Prefix is still open.

### When a provider must be ready

If a package lists a tool in both `RDEPEND` and `PDEPEND`, the tool must
be ready for `pkg_preinst`. The [resolver](../../internal/resolve/phase_order_test.go)
orders the provider first. The [saved plan check](../../internal/planvalidate/phase_order_test.go)
also requires a direct or transitive wait so parallel workers respect that order.
An installed version can satisfy the dependency during an upgrade when its
version, slot, and USE flags match. An impossible branch of `|| ( ... )`
cannot justify the EAPI 7 circular runtime exception.

During an EAPI 7 runtime cycle, the first package can be installed while
a runtime dependency is still queued. A [client outside the cycle](../../internal/planadapter/usable_test.go)
must wait until the tool and its runtime dependencies are ready, use a
complete alternative, or finish before a working tool is replaced.
The order printed in the plan alone cannot guarantee that timing.
The test checks 768 schedules across three client EAPIs, with and
without a previous installation.

If a [post-install hook fails](../../internal/integration/phase_order_test.go)
after commit, Arise keeps the installed files and database record.
[Jobs waiting on that action](../../internal/executor/post_commit_test.go)
stay in the checkpoint while independent work finishes. The batch exits
with an error if any jobs were blocked. Fix the reported problem before
running `arise --resume`. The checkpoint excludes the committed package,
so resuming will not retry its hook.

If Arise [stopped during finalization](PMS_RETRY.md), `--resume` cannot
tell whether the package committed or its hooks finished. Wait for any
active transaction to finish. Keep the checkpoint, run `arise recover status`
and check the installed package and log before making a fresh plan.

The [cross-build test](../../internal/integration/build_availability_test.go)
runs a host tool through every required source phase, reads target
headers from a separate sysroot, and checks runtime dependencies in a
Prefix. It also checks host install tools in EAPIs 8 and 9, runs the
saved configuration hook and checks removal hooks during an upgrade.

[Standalone removal](../../cmd/arise/standalone_hooks_test.go) checks
the installed snapshot before running a custom hook. The tests cover
setup, installation, configuration, and removal on EAPIs 7–9. They check
the saved build state, payload order, and access to protected files when
run as root. The Portage-style snapshots are synthetic.

On EAPIs 8 and 9 a standalone unmerge can run after an `IDEPEND` tool
has left the system. The [removal audit](PMS_REMOVE.md) covers actual
removals with Arise, Portage, and pkgcore, including the two hook traces
and the interpretation of table 8.1.

For `cat/lib:=`, a sub-slot change also makes the consumer wait for
the replacement. A build against `SLOT=0/1` records `cat/lib:0/1=`,
which `SLOT=0/2` cannot satisfy. With [separate roots](../../internal/planvalidate/committed_test.go),
the runtime ABI comes from `SYSROOT` and must also be available in
`ROOT` at installation. Build host tools use `BROOT`. A build-only job
can defer installing ordinary runtime dependencies. Arise still checks the
syntax of every supported dependency field and needs a provider for each
active ABI binding. For a binary install, Arise checks the recorded
`DEPEND` and `BDEPEND` syntax without requiring the original build tools.

With several slots installed, `cat/lib:=` binds to the highest matching
version. Even a downgrade that preserves the sub-slot can change which
slot wins. The [schedule checks](../../internal/planadapter/slot_rank_test.go)
cover 96 combinations per EAPI of two replacements and the waits before
a consumer starts.

Arise can repair a missing dependency while it is solving a plan.
[Verification of a fixed transaction](../../internal/resolve/transaction_audit_test.go)
checks only the actions it was given. It rejects a [missing post
dependency](../../internal/planadapter/post_batch_test.go) even when its
ebuild is available.

If a required `PDEPEND` package fails after its parent commits, fix the
reported cause and preview the remaining work with `arise --pretend --resume`.
The [batch tests](../../internal/integration/batch_test.go) check that the
checkpoint retains the failed package and that the original world selection
survives. They use native upgrades and downgrades under a Prefix.

Use `cat/lib:0=` in the ebuild to request a binding. Only a built package
can supply the recorded form `cat/lib:0/1=`. Keep equals slot operators
out of `PDEPEND` and `|| ( ... )`, even in disabled branches. To locate
malformed installed dependencies without changing any files, run
`arise doctor vdb`.

If Arise reports that it cannot bind a dependency, check the indicated
build root for a matching provider and
run `arise doctor vdb` on that root. Restore damaged metadata from a
matching backup before retrying. Guessing a sub-slot can conceal an ABI
mismatch.

Run `make compare-slot-bindings` on a stable installed database, or set
`PMS_VDB=/mnt/gentoo/var/db/pkg` for a mounted system. This read-only
check compares `:=` and named slot bindings with installed versions
ranked by Portage and pkgcore on the host. It reads package directory
names and metadata without running programs from the target.

Run `make compare-phase-order` with Portage and pkgcore installed to compare
pretend plans in an empty temporary root. Arise, emerge 3.0.82.2 and
pmerge 0.12.47 placed the tool first on EAPIs 7, 8, and 9. This reproduces
the dependency pattern in `dev-perl/Template-Toolkit-3.102.0`, which lists
`dev-perl/Text-Autoformat` in both fields. The test uses a two-package
fixture. Run `make test-pms` to check the actual merge phases with Arise.

### Review a batch removal

Use `arise --pretend uninstall cat/provider cat/client` to see the order
before approving it. Arise can move the client ahead of its provider
when removal hooks or shared libraries require it. Only the selected
packages can be removed. Add `--json` before `uninstall` to inspect the
ordered `uninstall` array.

If Arise reports a cycle, check the installed packages’ `RDEPEND` and
`NEEDED.ELF.2`. Retain a usable alternative provider or upgrade a
consumer to break the cycle. Preview again before removing anything.

### When an upgrade needs the old provider

If a plan reports a missing dependency for `pkg_prerm` or `pkg_postrm`,
check the **installed** package’s `RDEPEND`, `USE`, and `DEFINED_PHASES`.
An old hook can still need a tool that the new ebuild no longer mentions.
Arise keeps the matching version available through cleanup. A complete
phase list without removal hooks avoids the extra wait.

For example, if an incoming virtual blocks an old Perl module and needs
the new Perl, Arise can unmerge the module just before replacing Perl.
Its hooks run with the old interpreter. The virtual sees the new one.
An existing unsatisfied atom does not hide the loss of another provider.

For `|| ( =cat/lib-1 =cat/lib-2 )`, the old hooks can also run with
version 2. If the incoming client needs version 2 to build, Arise can
install it first. For a grouped alternative such as `( cat/tool cat/data )`,
both packages must be ready. If the alternative is ready before the old
provider leaves, cleanup can run on either side of the switch.
With parallel jobs, inspect the prerequisites
in the saved plan. The printed order alone cannot guarantee that a job
has finished.

If the old hooks and incoming package require incompatible versions in
the same slot, look for an intermediate upgrade that works with both.
Review a new pretend plan before proceeding. Avoid forcing the upgrade
with `--nodeps`.

## Audit checklist

| Chapters | Start with | Remaining checks |
| --- | --- | --- |
| 2–3 | [EAPI checks](../../internal/phaseproto/protocol_test.go) and [names and versions](../../internal/atom/) | Alternate metadata inputs, saved environments, and wildcard edge cases |
| 4–5 | [Repository configuration](../../internal/portage/) and [profiles](../../internal/profile/) | Repository precedence, profile migration, and profile overrides in package environments |
| 6–7 and 14 | [Ebuilds](../../internal/ebuild/) and [cache reader](../../internal/metadata/) | Variable defaults, live repository changes during indexing, and wider uncached evaluation |
| 8 | [Installed slot bindings](../../internal/rebuild/rebuild_test.go) and [graph transitions](../../internal/resolve/resolve_test.go) | [Nested choices](#compare-use-constraints), simultaneous replacements, cross-root execution, and binary upgrades |
| 9–12 | [Worker](../../internal/phaseproto/) | Mixed-manager interference, environment, and command failures |
| 13 | [Merge tests](../../internal/merge/) | Full ebuild installs under Gentoo SELinux policy and cross-slot library preservation |

For example, when a provider changes from slot `0/1` to `0/2`, a consumer
built with `:=` and recorded as `:0/1=` needs attention. A dependency on
`:*` accepts any slot. It does **not** request that rebuild. Preserving a
shared library for an existing ELF consumer is a separate operation.

### Shell requirements by edition

Chapter 6 of [PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-580006),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-580006), and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html#x1-600006) sets the
interpreter rules. Run the [shell tests](../../internal/phaseproto/pms_shell_test.go)
and [startup tests](../../internal/phaseproto/startup_test.go) with the
commands below. Use the case names to find each check in the matrix.

| Manager behavior | Applicable editions | Checks |
| --- | --- | --- |
| Require a suitable Bash interpreter | 7, 8, 9 | `TestPMSShell/*/version` checks the selected binary. An older interpreter must report the EAPI and minimum version before sourcing a deliberately failing ebuild. |
| Select the exact compatibility level where possible | 7, 8, 9 | `TestPMSShell/*/compat` checks global and phase scope. `TestPMSWorkerStartup` changes the level between phases and in saved state. |
| Keep compatibility settings out of child processes | 7, 8, 9 | `TestPMSWorkerStartup` checks the export attribute and a child environment. `TestPMSBinaryStartup` repeats this through a binary upgrade. |
| Fail on unmatched global filename patterns | 7, 8, 9 | `TestPMSShell/*/glob` requires the expansion error even if later commands succeed. `compat` also checks that the option is off in a phase. |
| Start with `umask 022` and reset it for each phase | 9 | `TestPMSShell/*/umask` starts at `077`, changes the mask twice, and checks a file created after restoring state. Arise also runs this control for 7 and 8. |

Encoding, line endings, and restrictions on global ebuild code apply to
ebuild authors. PMS 8 and 9 also limit name references to local scope.
These checks cover the manager’s shell setup. They do not certify ebuild
contents or require that the manager reject every invalid script.

## Compare alternate environments

Run [the environment check](../../scripts/check_pms_environments.py)
from the Arise checkout on Gentoo. Choose any combination of the options
below. Use trusted stage3 roots for the host architecture and verify
the stage3 signatures before extraction.

```sh
python3 -B scripts/check_pms_environments.py --host
python3 -B scripts/check_pms_environments.py --stage3 openrc /srv/openrc --stage3 systemd /srv/systemd
python3 -B scripts/check_pms_environments.py --bash 7 /opt/bash-4.2/bin/bash --bash 8 /opt/bash-5.0/bin/bash --bash 9 /bin/bash
python3 -B scripts/check_pms_environments.py --old-bash /opt/bash-4.1/bin/bash
```

The stage3 checks require Bubblewrap and unprivileged user namespaces.
They mount the extracted system and `/var/db/repos/gentoo` read-only.
Use `--repo DIR` for a different Gentoo tree. The root supplies Bash,
Portage, its own profile selection, and the installed database. The test
compares Arise with Portage on architecture, CHOST, global USE, and selected
installed versions, then runs `doctor vdb` and the phase fixtures. A
skipped fixture or missing result fails the check. No init system boots.

`--bash` selects a particular interpreter for disposable worker fixtures.
It checks each supported EAPI through the specified one and verifies
that the shell rejects newer EAPIs. `--old-bash` checks
that Bash 4.1 rejects all three. Use old interpreters only with trusted
tests in an isolated environment.
The fixtures cover startup, nested eclass metadata, USE projection, phase
state, patch application, version helpers, system commands, archive
extraction, documentation installation, debug calls, `edo`, output,
pipeline status, fatal errors, banned commands, external helpers, USE and version queries.
Each root needs GNU sed 4 or later, GNU patch 2.7 or later, and GNU
findutils 4.4 or later for this check. It verifies the actual providers
inside a phase. Substitute implementations need separate validation.
The runner selects all per-EAPI worker cases in the
[compatibility manifest](../../scripts/check_compatibility.py). This
includes `econf` argument ordering, `emake`, sandbox commands, and
stripping compiled objects. Provide Gentoo sandbox, a C compiler,
binutils, file, GNU make, GNU tar, gzip, bzip2, xz, unzip, and zstd.
The tests use stand-ins for the EAPI 7 legacy archive tools.

To check a profile difference by hand, compare `arise info --value USE` with `portageq envvar USE`.
The global list includes expanded and forced flags and excludes masked
ones. Individual packages can have different USE selections.

On 2026-12-17 the same Gentoo tree produced these
[results](pms-environments.txt). Each root passed 1,145 worker cases across EAPIs 7–9. The USE counts are exact set
matches against that root’s Portage. All three installed databases
passed `doctor vdb`.

| amd64 profile under `default/linux/amd64/23.0` | Portage | Enabled flags | Installed records |
| --- | --- | ---: | ---: |
| `split-usr/desktop` host | 3.0.82.2-r1 | 232 | 1,293 |
| Base profile, merged OpenRC stage3 of 2026-12-06 | 3.0.83-r1 | 153 | 292 |
| `systemd`, merged stage3 of 2026-12-13 | 3.0.83-r2 | 155 | 317 |

Each passing cell covers 378 worker cases for EAPI 7, 381 for EAPI 8,
or 386 for EAPI 9. Each refusal reported the required version before
sourcing the ebuild.

| Bash | EAPI 7 | EAPI 8 | EAPI 9 |
| --- | --- | --- | --- |
| 4.1.0 | Refused | Refused | Refused |
| 4.2.0 | Passed | Refused | Refused |
| 5.0.0 | Passed | Passed | Refused |
| 5.3.20 | Passed | Passed | Passed |

## Check a change

Run `make test-pms` with loopback available for the transfer fixtures.
The sandbox tests require Gentoo's `sandbox` executable. They deliberately
attempt denied operations on temporary files and check for violations.
Install GNU tar, GNU ar, gzip, bzip2, xz, unzip, and zstd for the archive
checks. Shared tests count once. Run
`make test-live-phase-contract` on a Gentoo test machine with Portage and
a multilib toolchain to compare reference behavior. The
[version comparison](../../internal/phaseproto/version_live_test.go)
checks 5,400 operator results and 198 component and separator results
per EAPI against the installed Portage helpers. See the
[three test tracks](../../COMPATIBILITY.md) for the other checks.

Run `make test-live-builds` for a comparison of source builds on EAPIs
7, 8, and 9. It requires Portage and the tools in the
[build fixtures](../../internal/phaseproto/build_system_live_test.go).
The tests compare staged trees in temporary directories, run sample
binaries, and check protected configuration. A missing tool fails this
target. No packages are merged into the host.

Report a discrepancy with the EAPI, profile, minimal ebuild, selected USE
flags, expected PMS behavior, and actual result. Include the relevant PMS
section. If Portage differs from the specification, record both outcomes.
Keep each requirement open until positive and negative cases pass on each
applicable EAPI.

## Diagnose a default build

Run `go test -count=1 ./internal/phaseproto -run '^TestPMS(DefaultBuild|Unpack|UnpackBehavior|InstallDocs|EconfOptions)/9/'`.
Replace `9` with the package EAPI. If the wrong source was extracted,
check whether the ebuild passes a bare name (read from `DISTDIR`) or a
path such as `./source.tar.gz` (read from the current directory). For a
Debian archive, unpack the desired member separately after extracting the
outer archive.

An unknown suffix is skipped. A failed extraction stops the phase.
With `nonfatal unpack`, check the return status before using any files.
Arise stops at the first error and discards incomplete single-file
decompression output. An archive extractor can still leave partial files.

For a corrupt gzip file, Arise applies PMS §12.3.1 to the extraction
failure and returns a nonzero status under `nonfatal`. Portage 3.0.82.2-r1
aborted the phase in this test on EAPIs 7–9. For ebuilds that run on both
managers, avoid relying on recovery after `nonfatal unpack`.

If installed documentation is missing, check `DOCS` and `HTML_DOCS`.
Unset `DOCS` selects nonempty defaults such as `README*`. An empty string
or empty array disables those defaults. Use an array for filenames with
spaces and a scalar for patterns such as `docs/*.txt`. `einstalldocs`
restores the previous `docinto` directory even after a nonfatal failure.

Use `docinto /` to reset the documentation destination. PMS §12.3.10
specifies one argument. Arise 0.1.5 also accepts Portage’s
bare `docinto` shorthand used by Cyrus SASL and dnsmasq. The
[Portage comparison](../../internal/phaseproto/live_portage_test.go)
checks both forms on EAPIs 7, 8, and 9.

### Check configure and make arguments

Run these tests from the source tree. They record the actual arguments
passed to a configure script and a make program for each EAPI.

```bash
go test ./internal/phaseproto -count=1 -run 'TestPMS(Econf|Emake|Libdir|ExternalCommands)|TestLibraryHelpers'
```

Run `make test-live-autoconf` with Autoconf, GCC, and GNU Make installed.
The [fixture](../../internal/phaseproto/autoconf_live_test.go) generates a
configure script and checks installation paths in temporary images. It
runs without a Portage installation.

| Symptom | Check | Test |
| --- | --- | --- |
| Native build reports cross-compilation | Check `CBUILD` and `CHOST`. Arise defaults an unset `CBUILD` to the effective `CHOST`, as Portage does. An explicit empty `CBUILD` suppresses `--build`. | `TestNativeBuildTuple`, `TestNativeEconfBuildTuple` |
| Wrong install path | Check `EPREFIX`, `ESYSROOT`, `CBUILD`, `CHOST`, and `CTARGET`. Caller arguments follow the defaults. | `TestPMSEconfLayout` |
| Unexpected configure flag | Inspect `configure --help` in `ECONF_SOURCE`. Feature names are case-sensitive. EAPIs 8 and 9 require both shared and static support before disabling static libraries. | `TestPMSEconfContext` |
| Wrong library directory | Check whether `ABI` is set and whether `LIBDIR_$ABI` exists. An explicitly empty ABI selects `LIBDIR_`. An absent mapping leaves configure to choose and makes `get_libdir` return `lib`. An empty mapping suppresses the default configure argument and prints an empty value. | `TestPMSEconfOptions`, `TestPMSLibdirLookup` |
| Lost make options | Check all lines of `MAKEOPTS`. The external `emake` passes user options before ebuild arguments. | `TestPMSEmakeInvocation`, `TestPMSExternalCommands` |
| Configure stopped early | Check the help probe and the configure run separately. Either failure aborts the phase unless the caller uses `nonfatal`. | `TestPMSEconfContext`, `TestPMSEconfOptions` |

[Current PMS §12.3.8](https://projects.gentoo.org/pms/9/pms.html#x1-13000012.3.8)
uses `/` for an empty sysroot and gives `--exec-prefix` priority over
`--prefix` for the automatic library directory.
[PMS 7](https://projects.gentoo.org/pms/7/pms.html#x1-12800012.3.8)
printed the sysroot literally. Both that edition and
[PMS 8](https://projects.gentoo.org/pms/8/pms.html#x1-12800012.3.8)
only mentioned `--prefix` in algorithm 12.2.
[Appendix C.2](https://projects.gentoo.org/pms/9/pms.html#retroactive-changes)
documents the later corrections to feature matching and static detection.

With `ABI=amd64` and `LIBDIR_amd64=lib64`, `econf --libdir=/mine`
passes `--libdir=/usr/lib64` among the defaults on a native root, then
`--libdir=/mine` as the final argument. Section 12.3.8 puts caller
arguments after the defaults and algorithm 12.2 supplies the default
whenever the ABI mapping is nonempty. GNU Autoconf honors the last
value. Portage 3.0.82.2 and pkgcore 0.12.47 pass only the caller value.
A custom configure script that rejects repeated options can fail here.
`TestPMSEconfOptions` checks the argument order. Run
`make test-live-autoconf` to check the final installation path.

## Check a variable lost between phases

If a package builds only when phases share a shell, compare the shell
value and `printenv` after a restart. PMS 11.2 requires a package’s
non-local variables to survive, including the export status of an
exported variable. A function’s locals stay in that function.

Run `go test -count=1 ./internal/phaseproto -run '^TestPackageStateComparison$'`
for Arise. To compare other managers, copy the
[probe ebuild](../../internal/phaseproto/testdata/state-probe-1.ebuild)
to `app-misc/state-probe/state-probe-1.ebuild` in a disposable repository.
Use a fresh build directory and update the Manifest for each EAPI.
Run `ebuild state-probe-1.ebuild unpack` from the package directory or
`pebuild app-misc/state-probe unpack`. Check `state.result` in the
package’s temporary directory. Each row gives the name, shell value,
and child process value.

On 2026-12-16 each manager gave the same results on EAPIs 7, 8, and 9.
The probe deliberately uses names
that resemble session or compiler settings.

| Package-created variables | Arise | Portage 3.0.82.2-r1 | pkgcore 0.12.47 |
| --- | --- | --- | --- |
| `PROBE_LAYOUT` | Kept | Kept | Kept |
| `SSH_SUPPORTED_FORMATS`, `XDG_DATA_LAYOUT`, `XDG_CONFIG_FORMAT` | Kept | Lost | Kept |
| `DISTCC_HELPERS`, `CCACHE_TESTS` | Kept | Lost | Lost |

## Compare list and version helpers

Run `make compare-list-version` with Bash 5.3 and both Portage and
pkgcore available to Python 3. The [comparison](../../internal/phaseproto/list_version_live_test.go)
checks the installed helper scripts against the same 50 examples per
EAPI as Arise. It reports reference differences without failing on them.
A missing helper or incomplete run fails the check.

On 2026-12-16, Arise matched all 50 expectations per EAPI. Portage
3.0.82.2 differed on 11 and pkgcore 0.12.47 on 14. Several calls
exercise the same underlying condition. These counts describe the
selected inputs and include interpretation choices.

- `has foo Foo` should return false even if an ebuild enabled
  `nocasematch`. Check spelling if a configure switch changes.
- Arise reads `08-09` as decimal indices. For portable ebuilds, use
  `8-9`. Both reference scripts treated `08` as invalid.
- `ver_cut 0- ___` yields an empty line in Arise because the input has
  no components. Both references printed the underscores.
- For `ver_rs 0- '' 0- : '+A0!'`, Arise uses the original separator
  positions and prints `:A:0:`. Both references printed `A:0:`.
  Avoid overlapping substitutions when targeting all three managers.

## Check pipeline failures

Check a pipeline immediately, before another command overwrites its status.
For EAPIs 7 and 8 use `assert "pipeline failed"`. In EAPI 9 use
`pipestatus -v || die "pipeline failed"` to print every status and stop
on failure. Use `nonfatal` only when the caller can handle the error.
An explicit `die` still aborts the build unless called with `-n` under
`nonfatal`.

Run `make compare-pipestatus` with Bash 5.3 and Python 3 installations
of Portage and pkgcore. The [probe](../../internal/phaseproto/pipeline_live_test.go)
runs pipelines of one to four commands with exit codes 0, 1, 17, and 255.
It checks the last nonzero status, quiet output, and verbose output with
both standard and custom field separators. Arise, Portage 3.0.82.2 and
pkgcore 0.12.47 each matched all 1,020 expected results.

## Diagnose unexpected phase output

Use `einfo` or `ewarn` for diagnostics and `printf` for values a caller
will capture. For example, `options=$(get_options)` should capture only
the options even if `get_options` calls `ewarn`. Use `einfon` to leave a
line open. A `\c` escape ends a message without adding a newline.

Pass the original status to `eend` immediately after the command.
It returns that status, so a failed operation still needs handling.

```bash
ebegin "Checking generated files"
nonfatal emake check-generated
eend "$?" "Generated files are stale" || die "Regenerate the files"
```

Run `go test -count=1 ./internal/phaseproto -run '^TestPMSOutput/9/'`
to check the messages from global scope, metadata evaluation, and phases.

Run `make compare-output` to compare [nine calls](../../internal/phaseproto/output_live_test.go)
on EAPIs 7, 8, and 9. The probe runs an Arise phase and sources the installed
Portage and pkgcore shell helpers directly. It checks the message within
stderr, stdout, exit status, and selected newline behavior. The results
below were identical across all three EAPIs on Bash 5.3.20.

| Helpers | Matches per EAPI | Observed differences |
| --- | ---: | --- |
| Arise | 9/9 | None in these calls |
| Portage 3.0.82.2 | 6/9 | Dropped a NUL byte and the text before `\c`. Joined `einfon` arguments with the caller’s colon separator. |
| pkgcore 0.12.47 | 5/9 | Expanded literal `\123` and used the colon separator. Both `ebegin`/`eend` pairs wrote a newline to stdout. |

These results describe the selected calls with output redirected to files.
The test reports differences with peers and fails on Arise mismatches or
an unavailable helper. It does not compare full build logs or rank overall
PMS compatibility.

## Diagnose an install helper

Inside a phase, `type -t doins` and `type -t emake` should print
`file`. Use `type -P nonfatal` to locate the executable used by
`xargs`. Arise creates these commands in a private directory for the
worker. Keep its entry in `PATH` when adding a toolchain. The build
temporary directory must allow execution.

Use `readlink "$ED/path/to/file"` to check a staged link. Both `doins`
and `newins` preserve the link even if its target is missing. Portage
3.0.82.2-r1 rejects a dangling source for `newins`. To install the
contents instead, resolve the source first. Library helpers install
relative links. Check the link chain under `$ED/usr/$(get_libdir)`.

Pass a pipe or a redirected file to `newins - name`. All `new*` helpers
reject terminal input in this form. If a destination becomes a symlink,
select a real directory inside the image before trying again.

Call `docompress` and `dostrip` inside `src_install`. Give paths relative
to the image root, such as `/opt/tool`, even under Prefix. An exclusion
wins over a later inclusion. With `RESTRICT=strip`, use `dostrip /opt/tool`
to select just that file. Check `FEATURES` for `nostrip` if symbols remain.
Arise also leaves hard-linked files intact and skips compression if an
excluded link needs the original name. Arise checks compressed data even
when a filename lacks an extension, including zstd streams that start
with a skippable frame.

For a failed default test, look for missing prerequisites of `check`
or `test` in the build log. Arise probes GNU make in the C locale.
An absent `check` target permits trying `test`. Other probe errors stop
the build. If a custom make wrapper changes the diagnostic for a missing
target, define `src_test` explicitly.

## Diagnose an unsupported EAPI

An EAPI is an exact identifier. For example, `09` is unknown. Changing
`package.unmask` cannot add support for it. Use
`arise query --best-visible cat/pkg` to check for another version. To inspect a record still present
in an older index, request it explicitly.

```sh
arise query --metadata=EAPI,SLOT '=cat/pkg-2'
arise query --metadata=EAPI,SLOT --type=binary cat/pkg
```

* **2.1–2.2**. The [capability table](../../internal/eapi/eapi.go) recognizes
  EAPIs 0 through 9 for historical metadata and profiles. Arise executes
  EAPIs 7, 8, and 9. The [resolver](../../internal/resolve/unknown_eapi_test.go)
  can fall back to a recognized version. An unknown installed EAPI stops
  [graph construction](../../internal/graph/graph.go) and
  [package moves](../../internal/moveinst/moveinst_test.go). Preserve the
  VDB and check the entry against its original build before any repair.
* **2.3**. Reserved names grant no capabilities. The
  [identity tests](../../internal/eapi/eapi_test.go) include a reserved
  experimental name and an unknown integer.
* **Legacy binary indexes**. A missing EAPI in a version 0 Packages index
  defaults to `0`. The [metadata query](../../internal/repositoryquery/query_test.go)
  can read this record. It is ineligible for installation.
* **Local binary packages**. An archive without an EAPI can appear in
  an inventory. Arise skips it when selecting a build, including when
  it has the newest build ID. Check both lookup paths with
  [TestPMSMissingBinaryEAPI](../../internal/binpkg/unknown_eapi_test.go).

## Check names and versions

Run `make test-live-versions PORTAGE_REPO=/var/db/repos/gentoo` with
Python 3.14 and Portage. The [comparison](../../internal/resolve/version_live_test.go)
checks how each cached package name splits into category, name, version, and
revision. It compares every pair of versions of the same package. Portage
3.0.82.2 agreed on 33,471 identities, 34,805 repository pairs and 31,626
synthetic pairs on the snapshot below.

Run `make compare-version-operators` with Portage and pkgcore installed
for Python 3.14. Each of nine constraints gets one matching and one
nonmatching version per EAPI. The resolver must select or reject the
only candidate as expected. The comparison reports each disagreement
with the other managers separately. Across 54 checks, Portage 3.0.82.2
differed on six and pkgcore 0.12.47 on three. All differences came from
the same two expressions repeated across EAPIs 7–9.

* **3.1–2**. [Atom tests](../../internal/atom/atom_test.go) cover long names,
  5,000-digit components and 4,096 repeated components. [Recipe tests](../../internal/resolve/dependency_flags_test.go)
  include invalid names in disabled groups. The [worker](../../internal/phaseproto/metadata.go) checks file
  availability separately before executing a planned source phase.
* **3.3–4**. If `arise index` reports equivalent versions such as `1.0`
  and `1.000-r0`, correct the duplicate in the named repository and rerun
  the command. The [index test](../../internal/ingest/ingest_test.go)
  preserves the previous records and allows equal versions in different repositories.
* **8.3.1 and appendix C**. Arise matches both `~cat/pkg-1.01` and
  `=cat/pkg-1.01*` against `cat/pkg-1.010-r1`. The numeric components
  compare equal. The tilde ignores revisions and the wildcard allows
  additional components. Portage rejects both matches. pkgcore accepts
  the tilde match and rejects the wildcard match.
  [Resolution](../../internal/resolve/dependency_flags_test.go) and the
  [final plan check](../../internal/planvalidate/planvalidate_test.go)
  use the same comparison.
* **11**. [Prefix tests](../../internal/rebuild/prefix_test.go) check that
  `probe-1_rc-r01` supplies `PV=1_rc`, `PR=r01`, and `PF=probe-1_rc-r01`
  to the build.

## Check repository layout and moves

Run `make test-live-layout` with Python 3.14 and Portage. The
[comparison](../../internal/walker/layout_live_test.go) reads each configured
repository separately. On the same snapshot Arise and Portage agreed on
37,636 versions and 650 update commands across six repositories. The check
compares line order within each file. PMS leaves file order unspecified.

Use `arise maintain moveinst --check` to find pending changes, then
`arise --pretend maintain moveinst --fix` to review the plan. A package
rename includes its saved ebuild if present. A versioned slot move only
changes matching installed packages. Arise leaves broad dependencies alone
when it cannot establish which versions they refer to. Review those with
`arise doctor deps` after the repair.

The [source scan](../../internal/walker/layout.go) uses the categories of
the repository and its masters when declared. If no list exists it discovers
categories from the tree. Profile parents must still resolve inside a
configured profile root.

## Check system information

Use `arise info` to see the installed versions requested by
`profiles/info_pkgs`. For scripts, `arise --json info` returns the full
names and versions in `results[0].installed_packages`. A repository cannot
make Arise print arbitrary environment variables through `info_vars`.

### Look up a USE flag or license

```sh
arise info --use-desc gentoo X www-client/firefox:clang
arise --verbose installed --uses sys-apps/portage
arise info --license-path gentoo GPL-2 MIT
```

A package-specific query searches `profiles/use.local.desc` in the
selected repository and its masters before falling back to `use.desc`.
Arise also checks Gentoo's `profiles/desc/*.desc` for expanded flags.
Add `--verbose` before `info` to see which file and line supplied each
description. In a batch, an invalid or missing name stops the command
before it prints results.

A planned source build checks the evaluated `LICENSE` against the selected
repository and its declared masters before running each phase. An absent
name can come from a master. Fix an empty file, broken link, or special
file in the overlay itself. Relative links must stay within the repository.
Restoring the file alone needs no reindex. A changed declaration requires
a fresh plan. The [Prefix test](../../cmd/arise/prefix_test.go) also checks
that a local binary can still be installed with the source license offline.

The installed view pairs recorded USE flags with current descriptions.
`+` means enabled, `-` disabled, and `?` unknown because the installed
USE record is missing. An absent repository leaves recorded states
available. If IUSE comes from the index, Arise labels it and checks
the recorded origin. With no origin it skips ambiguous matches.

Run `make test-live-info` to compare the list with Portage's installed
database and look up every distinct license from the configured md5 caches.
The [test](../../cmd/arise/info_live_test.go) includes inactive LICENSE
branches. It checks that each file is readable and nonempty. It cannot
establish the legal completeness of a license or check uncached packages.
The same target compares each USE description with its source line.

On December 16, 2026 the check found 839 distinct repository and license
pairs across 37,522 cached versions. It matched 401 global and 10,414
package-specific descriptions. These checks cover the reader. Repository
authors are responsible for providing the descriptions and license texts.

## When REQUIRED_USE blocks a phase

Check which flags the package requires and which flags you selected.

```bash
arise --pretend app-editors/vim
arise doctor deps
```

The [EAPI 7 rule](https://projects.gentoo.org/pms/7/pms.html#x1-800008.2.7)
and its [EAPI 8](https://projects.gentoo.org/pms/8/pms.html#x1-660007.3.4)
and [EAPI 9](https://projects.gentoo.org/pms/9/pms.html#use-state-constraints)
counterparts apply before any phase, including `pkg_pretend` and
`pkg_nofetch`. Arise can still read metadata to explain the constraint.
The worker checks the expression after loading eclasses or saved state.

For a source build, review the package’s `package.use` entry and preview
again. For a binary, choose a build with suitable flags or rebuild from
source. Changing local defaults cannot change its recorded selection.
For an installed hook, run `arise doctor vdb` and inspect the package’s
`USE`, `IUSE`, `IUSE_EFFECTIVE`, and `REQUIRED_USE` files. A missing
`USE` file cannot prove that a constraint is satisfied. Preserve the record
before restoring it from a matching backup. Repository metadata alone
cannot recover the original USE selection.

`arise doctor deps` checks the recorded flag names when `IUSE_EFFECTIVE`
is available. For older installations, `arise doctor deps --suggest`
can also check against the current profile. A profile change may explain
a discrepancy. Check the original build records before attempting repair.

A disabled flag is still declared. If a profile supplies `foo` and leaves
it off, `cat/lib[-foo]` can match and `cat/lib[foo(+)]` cannot. The
`(+)` default applies only when the library lacks the flag. Arise uses
the build profile for a source plan and the saved `IUSE_EFFECTIVE` for an
installed package. An empty file records an empty set. A missing file
leaves the historical implicit flags unknown.

A complete Arise snapshot lists the functions present at installation.
If both `pkg_prerm` and `pkg_postrm` were absent, removal can proceed
without executing old code. An empty `DEFINED_PHASES` file alone does
not establish this. When an older Arise snapshot lacks the body of
`pkg_postrm`, Arise keeps a temporary copy of the stored ebuild so the
hook remains available after the old database entry is removed.

## Check dependency choices

If Arise selects an older version, request the newer version explicitly
with `arise --pretend '=category/package-2'` to see why it was rejected.
An unsatisfied `REQUIRED_USE` may have a valid USE change. A reference to
an undeclared flag needs a recipe or profile correction. Check the flag
with `in_iuse` before calling `use` in a phase if it can be absent.

For `foo? ( cat/lib )` or `cat/lib[foo(+)?]`, the requesting package
must declare `foo` or inherit it from the profile. This also applies
inside a disabled group. The `(+)` default only affects `cat/lib`.
A plain `cat/lib[foo]` only requires the flag on the library.

Run `make test-live-dependency-flags PORTAGE_REPO=/var/db/repos/gentoo`
to check the five package dependency fields, `LICENSE`, `PROPERTIES`,
`RESTRICT`, and `SRC_URI` against the active profile and each ebuild's
IUSE. This verifies cache digests without sourcing ebuilds. On 2026-12-15,
the five package dependency fields accounted for 551,453 flag references
across 86,181 nonempty fields in 33,471 package versions on one profile.
Repeat the check for profiles with different implicit flags.

For `|| ( ( cat/a || ( cat/b cat/c ) ) cat/d )`, installing only
`cat/a` leaves a dependency unsatisfied. The [choice tests](../../internal/resolve/alternatives_test.go)
exercise both planning and verification of a supplied transaction.
The [independent validator](../../internal/planvalidate/planvalidate_test.go)
also checks that a weak self-block still applies to other installed versions.

### Compare USE constraints

[Run the comparison](../../internal/resolve/required_use_live_test.go)
on a Gentoo tree with current md5-cache records and Python 3.14.

```bash
make test-live-required-use PORTAGE_REPO=/var/db/repos/gentoo
make compare-required-use PORTAGE_REPO=/var/db/repos/gentoo
```

The first command requires Portage. The second adds pkgcore. Each checks
the ebuild and eclass digests, validates flags against the active profile,
and compares Arise’s resolver and phase checks with the other managers.
A stale record, missing EAPI sample, or different answer fails the run.

All three agreed on the December 14, 2026 Gentoo snapshot. Each package
version with a nonempty `REQUIRED_USE` was tested four times using
no flags, declared defaults, all declared flags, and every other declared
flag in sorted order. The counts include repeated selections when these
sets coincide.

| EAPI | Versions | Selections | Differences from Portage 3.0.82.2 | Differences from pkgcore 0.12.47 |
| --- | ---: | ---: | ---: | ---: |
| 7 | 122 | 488 | 0 | 0 |
| 8 | 10,580 | 42,320 | 0 | 0 |
| 9 | 52 | 208 | 0 | 0 |
| Total | 10,754 | 43,016 | 0 | 0 |

This compares expression evaluation given identical flags. See
[profile decisions](#compare-profile-decisions) for differences when
each manager chooses its own flags.

#### Nested choices

Run `make compare-use-choices` to compare the three managers on
[synthetic expressions](../../internal/planadapter/use_choices_test.go).
The test checks the resolver, pre-phase checks, and installed-state audit
against a truth table. The comparison reports differences separately.

| Test set | Selections | Portage 3.0.82.2 differences | pkgcore 0.12.47 differences |
| --- | ---: | ---: | ---: |
| Eight expressions plus direct conditional controls, three operators across three EAPIs | 2,376 | 96 | 300 |

For example, with all flags off, Arise accepts
`|| ( ( a? ( b ) ) c )` in `REQUIRED_USE`. Both other managers reject
it. All 96 Portage differences involved that extra set of parentheses.
Arise treats the inner all-of group as satisfied when none of its
children requires a flag. In `|| ( a? ( b ) c )`, the disabled conditional
is a direct child, so Arise excludes it and requires `c`.

[Section 8.2.3](https://projects.gentoo.org/pms/9/pms.html#x1-780008.2.3)
specifies the direct-child rule. Arise applies it to package dependencies,
`REQUIRED_USE`, and `LICENSE`. In `|| ( ( a? ( cat/lib ) ) cat/other )`,
disabling `a` leaves a satisfied conjunction. In
`|| ( a? ( cat/lib ) cat/other )` it leaves `cat/other` as the only
choice. If every immediate alternative is disabled, the choice fails in
EAPIs 7–9. Avoid relying on the extra parentheses for portability.

### Compare license inventories

Run `go run ./cmd/pmscheck -op license-files` in Gentooling. Add
`-- /path/to/arise-pms-adapter` to check Arise. The 132 synthetic cases
ask whether every name exists, even when a USE flag is off or an
alternative is accepted. On December 16, 2026 Arise, Gentooling, Portage
3.0.82.2 and pkgcore 0.12.47 agreed on all 132.

For real expressions, run these commands in Gentooling with Portage available.

```sh
python3 cmd/pmscheck/license_inventory.py /var/db/repos/*/metadata/md5-cache > inventory.jsonl
go run ./cmd/pmscheck -cases inventory.jsonl -- /path/to/arise-pms-adapter
go run ./cmd/pmscheck -cases inventory.jsonl -- python3 cmd/pmscheck/reference.py pkgcore
```

Portage supplied the names for 2,943 distinct EAPI and expression pairs.
Removing one name at a time added 13,002 incomplete inventories. All four
matched those 15,945 answers. This comparison assumes declared flags and
uses synthetic inventories. Use `make test-live-info` to check actual files.

### Compare license choices

Run `make test-live-license` to check the resolver against frozen plan
validation on [grouped LICENSE records](../../internal/resolve/license_live_test.go).
The test reads verified cache records and the active profile. It exercises
four USE selections and three sets of accepted names per record. These
sets contain no names, all names, or every other name in sorted order.

To replay the answers, choose a new output path and run the following
commands with Arise and Gentooling checked out side by side.

```sh
PMS_LICENSE_CASES="$PWD/licenses.jsonl" make test-live-license
cd ../gentooling
go run ./cmd/pmscheck -cases ../arise/licenses.jsonl
go run ./cmd/pmscheck -cases ../arise/licenses.jsonl -- python3 cmd/pmscheck/reference.py portage
go run ./cmd/pmscheck -cases ../arise/licenses.jsonl -- python3 cmd/pmscheck/reference.py pkgcore
```

On the December 14, 2026 tree, Gentooling, Portage 3.0.82.2, and pkgcore
0.12.47 matched Arise for all 41,112 selections. These include 8,181
distinct inputs when counting the edition, expression, declarations,
enabled flags, and accepted licenses. Repeated inputs count once per run
on each package version.

| EAPI | Grouped records | Selections | Differences |
| --- | ---: | ---: | ---: |
| 7 | 191 | 2,292 | 0 |
| 8 | 3,196 | 38,352 | 0 |
| 9 | 39 | 468 | 0 |

Run `pmscheck -op license-match` for the separate 768 synthetic checks.
Both Python libraries differed on 36 selections in which a conjunction
or an enabled conditional had no active requirements. pkgcore also
accepted 24 selections with no active immediate alternatives. The
comparison uses synthetic policy inputs. It does not check which
licenses a particular administrator has accepted.

## Check a restricted download

See the [source download audit](PMS_FETCH.md) for request traces and failure cases.
Run `arise --fetchonly category/package` to fill `DISTDIR` without
building. If a manual download is required, Arise runs the ebuild's
`pkg_nofetch` instructions. Check `arise info --value DISTDIR`, put
the requested files there using the exact filenames and repeat the
fetch. Arise verifies the files against the Manifest.

`RESTRICT=fetch` also disables automatic mirrors. In EAPIs 8 and 9,
`fetch+` allows the named source and `mirror+` also allows mirrors.
Neither prefix unlocks another URL for the same file. An explicit
`mirror://group/path` uses the original path. An automatic mirror uses
the name after `->`. For an overlay, check its `profiles/thirdpartymirrors`
and then its masters for a missing group.

Run `make test-live-source-groups` with Portage available to Python 3.14.
It compares source order, renames, and filenames and checks the selected
files against each package's Manifest without downloading them. On
2026-12-16, all 36,947 selections across 30,325 versions agreed with
Portage 3.0.82.2. The 3,311 versions with parentheses in `SRC_URI` used
three flag sets. Other versions used one. The [transfer tests](../../internal/fetch/ftp_test.go)
use local servers. They do not measure public mirror availability.

## Check a blocked upgrade

Use `arise --pretend --verbose --update category/package` to inspect an upgrade.
Arise can replace a blocked version in its own slot even when another slot
has a newer release. Check the [block operator audit](PMS_BLOCK.md) for
examples of weak and strong blockers and how to replay a failed upgrade.

If a replacement clears a strong blocker, it must commit before its
requester starts. If an installed package needs to leave before compilation,
Arise warns in the plan. The requester's `before_build_removals` in
`arise --json --pretend category/package` lists the exact removal IDs.

A strong build blocker leaves after fetch verification and before
`pkg_setup`. If compilation fails, the removal remains committed. Check
`arise recover status` and inspect `arise --pretend --resume` before retrying.
Runtime and install blockers can wait until the new image is ready.

If another transaction owns the [resume checkpoint](../../internal/executor/checkpoint_test.go),
wait for it to finish. If the checkpoint changed while planning, run
`arise --pretend --resume` again to review the remaining work. Arise
checks the checkpoint before `pkg_pretend` and again before saving progress.
A rejected resume cannot overwrite a newer checkpoint.

A same-slot upgrade keeps the old version installed through the new
version's `pkg_preinst`. Arise reports a conflict if a strong blocker makes
that overlap illegal. It does not silently remove the installed version.

The [phase tests](../../internal/executor/removal_test.go) compare the VDB,
`has_version`, and `best_version` through setup, installation, and pre-merge
with a second slot still installed. The [resolver tests](../../internal/resolve/blocker_order_test.go)
check ordered replacements, impossible cycles, and separate build roots.
The [independent validator](../../internal/planvalidate/block_order.go)
checks the timing of incoming strong blockers against the frozen plan.
Both the independent audit and the executor reject plans that would write
to a separate BROOT or SYSROOT.

## Check a downgrade

Preview the exact version you intend to install. For example, if you
have version 2 in slot 0 and the repository still has version 1 in slot 0,
run the following with your own package name.

```sh
arise --pretend '=app-misc/demo-1'
```

Look for `D`, the installed version in brackets, and a downgrade in the
total. A same-slot downgrade must retire the old version. A different
version in an unoccupied slot can be a new install. With `--emptytree`,
installed packages cannot satisfy dependencies during selection, but
their removal hooks still need to run during replacement.

The [resolver tests](../../internal/resolve/replacement_action_test.go)
cover source and signed binary selection, separate roots, and `--nodeps`.
The [execution tests](../../internal/executor/upgrade_execution_test.go)
check that the old VDB entry and obsolete files disappear in both modes.

## Check a binary replacement

Run the lifecycle tests with Go and `gpgv`. They use disposable keys and roots.

```sh
go test ./internal/rebuild -run '^Test(PMSBinary.*Order|BinaryLifecycleRefusal|BinaryReplacementRollback|PortageBinary.*)$' -count=1 -v
```

A build-only job sets `MERGE_TYPE=buildonly` starting at `pkg_pretend`.
It runs the source phases and stops before `pkg_preinst`. The round-trip
test signs that image and metadata with a temporary key and installs them
in a second root. The binary install runs no source phases.

Preview a binary-only install with your trusted keyring.

```sh
arise --pretend -K --binpkg-require-signature \
  --binpkg-trusted-keyring /etc/portage/trusted.gpg app-editors/vim
```

For hooks in a binary, require signature verification with a trusted keyring.
Arise checks Portage’s saved declarations against the GPKG metadata without
executing them during preflight. During installation it checks the imported
function table and saves the result in the current Arise format. A package
with an explicit Arise ABI must already use the current version.

For signed Portage builds, the [resolver](../../internal/resolve/portage_runtime.go)
recognizes enabled dependency branches, resolved USE requirements, bound
subslots, and an added minimum glibc or musl version. It plans and independently
validates the concrete binary requirements. Changed alternatives, missing
requirements, and unrelated extra dependencies still block the match.

To repeat the [archive check](../../cmd/arise/portage_gpkg_test.go), put signed
Portage GPKGs with hooks in one directory. Supply the matching `Packages` file
to replay acquisition over loopback, or omit that variable for preflight only.

```sh
ARISE_TEST_PORTAGE_GPKGS=/tmp/archives \
ARISE_TEST_PORTAGE_KEYRING=/etc/portage/trusted.gpg \
ARISE_TEST_PORTAGE_INDEX=/tmp/Packages \
  go test ./cmd/arise -run '^TestPortageGPKGArchivePreflight$' -count=1 -v
```

Only in a disposable, isolated system, add `ARISE_TEST_INSTALL_PORTAGE_GPKGS=1`
to install and reinstall each package. Hooks can invoke system tools even
with a temporary ROOT. An upgrade with all hooks defined follows this order.

1. Run the incoming `pkg_pretend` independently. Discard its variable changes.
2. Run the incoming `pkg_setup` and `pkg_preinst`.
3. Run each predecessor’s `pkg_prerm` and `pkg_postrm` using its own saved environment.
4. Commit the new package and run its `pkg_postinst`.

If a predecessor needs removal hooks, check its `EAPI`, `DEFINED_PHASES`,
`ARISE_PHASE_ENV_ABI` (when present), and `environment.bz2`. A missing or inconsistent
snapshot can prevent a binary replacement. Use a source build if the
installed environment is from an older release. Never edit the ABI marker
to force acceptance. A failed removal hook rolls back the journaled
payload and VDB changes. External effects of a hook can survive rollback.
A failed `pkg_postinst` leaves the committed package installed.

## Check a slot change

When a recipe changes slot, one install can replace two installed packages.
For example, `probe-2-r1:2` takes the installed database path of
`probe-2-r1:1` and the slot of `probe-3:2`. Review both versions in
`arise --pretend category/package`. The JSON action includes
`"also_replaces_slot": "1"` for the additional removal.

The [planner](../../internal/planadapter/slot_move_test.go) checks both
installation records against the [worker test](../../internal/rebuild/slot_move_test.go)
scenario. The incoming hooks receive both versions in `REPLACING_VERSIONS`.
Each departing package runs its own removal hooks with
`REPLACED_BY_VERSION=2-r1`. The [binary replacement tests](../../internal/rebuild/binary_order_test.go)
check both removals and the incoming version list for signed packages. Both
departing packages see the incoming install’s `MERGE_TYPE` in `pkg_prerm`
and `pkg_postrm`, even if they were built differently.

For an ordinary uninstall, both removal hooks get an empty
`REPLACED_BY_VERSION`. The [phase tests](../../internal/phaseproto/profile_environment_test.go)
check that profile defaults, `package.env`, `ENV_UNSET`, and saved build
settings cannot change which packages the current transaction replaces.
They also check the child process environment for each EAPI.

The [installed USE test](../../internal/rebuild/pms_iuse_test.go) changes
the profile after installation. It checks eclass flags, prefixed and
unprefixed groups, and disabled flags against the installed `IUSE_EFFECTIVE`
and the values seen by `pkg_prerm`. The [phase state tests](../../internal/phaseproto/startup_test.go)
compare a single shell with a worker restart between phases. For example,
a package can export `SSH_SUPPORTED_FORMATS` without carrying the build
session’s `SSH_AUTH_SOCK` into the installed environment.

The [journal test](../../internal/merge/slot_move_test.go) forces a failure
after the second removal. The [restore test](../../internal/recoveryset/slot_move_test.go)
checks both records and an unrelated slot after two restores. Keep the
Arise version used to create a signed recovery set. An older reader may
reject the new `moved_to_slot` field.

## Check installed files

The [merge fixtures](../../internal/merge/pms_test.go) check regular file
mtimes, special permission bits, protected updates, and symlink targets.
The [protection tests](../../internal/merge/protection_test.go) check exact
paths, directory boundaries, and mask precedence under native and Prefix
roots for EAPIs 7, 8, and 9. They verify the installed bytes, permissions,
timestamps, and recorded ownership in `CONTENTS`.
[Portage interoperability tests](../../internal/portage/protection_env_test.go)
check the target's generated protection rules separately from PMS. Arise
reads only the two protection variables from `etc/profile.env` under EROOT.
It refuses links, nonregular files, and files over 1 MiB.
In a Prefix, an unset policy defaults to `/etc`. An explicit
`CONFIG_PROTECT="-*"` clears inherited paths, including that default.
A normal upgrade takes the next available `._cfg` name even when an older
pending file has the same text. This keeps the incoming mode and mtime.
If a protected file such as `/etc/resolv.conf` is a local symlink, an
incoming regular file also gets a [pending name](../../internal/merge/config_link_test.go).
Arise leaves the link and its target alone, even when the link is dangling.
Repeating a recovery can reuse its own pending update.

The [directory tests](../../internal/merge/directory_alias_test.go) install
through an existing `lib -> usr/lib` link. The link survives rollback and
unmerge. Both spellings participate in ownership and configuration checks.
A mounted root rejects absolute links to avoid following them into the host.

PMS §§13.2.2 and 13.6 constrain ebuilds. Arise accepts empty directories
and rejects pipes, sockets, and devices in the staged image. These are
[Arise policy checks](../../internal/merge/image_boundary_test.go).
Uninstall and replacement keep directories that have another owner or
contain local files. A second package can share a directory but cannot
replace it with a regular file or a symlink.

If cleanup reports an unreadable or malformed `NEEDED.ELF.2`, inspect
the named package and restore its metadata from a matching backup before
retrying. A package without ELF objects can legitimately lack this file.
Arise rolls back when an existing record cannot be read reliably.

The [binary fixtures](../../internal/binpkg/gpkg_test.go) check regular file
and hard link mtimes after a GPKG round trip. For EAPIs 7 and 8 the archive
writer removes the build image prefix from absolute symlink targets.
EAPI 9 keeps the original target.

In a disposable Linux guest with a non-root `portage` account, run as root

```bash
go test -tags=pms_guest ./internal/merge -run '^TestPMSGuestOwnership$' -count=1 -v
```

The [ownership test](../../internal/merge/ownership_guest_test.go) passed
on ext4 in a Firecracker guest for both direct and GPKG installs on all
three EAPIs. It checks the build user's UID and primary GID independently,
service ownership, special mode bits, and regular file mtimes. It uses
staged files.

For the [label test](../../internal/merge/selinux_guest_test.go), use a
disposable enforcing guest. Put `TMPDIR` on ext4 with extended attributes and
support for dates beyond 2262. Set `ARISE_TEST_LABEL` to a file context that
the guest policy allows on both files and directories. It must differ from
the default label for new directories.

```bash
go test -tags=pms_guest,pms_selinux ./internal/merge -run '^TestPMSGuest' -count=1 -v
```

Both install paths preserved the test context and a regular file mtime in
2300 down to the nanosecond on EAPIs 7, 8, and 9. An injected failure
restored the shared directory's original context, attributes, and mtime.
This run used a minimal enforcing policy. A full ebuild build under a
Gentoo SELinux policy remains open. The guest tests run separately from
`make test-pms`.

## Check cached metadata

`arise index` starts with the ebuilds in each repository. It reads the
EAPI from the first statement and skips unsupported versions without
sourcing them. A cache record needs a matching EAPI, an ebuild digest,
a slot, and matching digests for the listed eclasses. Arise looks up
eclasses in the same order as the build worker. On a miss, the sandboxed
worker evaluates global scope. If evaluation fails, the previous index stays
active. [Regression cases](../../internal/walker/verified_test.go) cover
a changed master eclass and a new overlay override.

Arise ignores legacy positional caches and checks the syntax of dependency,
USE, source, and policy expressions in md5-dict records. A syntax error
triggers a fresh evaluation. An empty or unset `RDEPEND` stays empty.

If a build reports **Source metadata changed**, run `arise index` and review
`arise --pretend CATEGORY/PACKAGE` before retrying. For indexed source
packages, the worker checks EAPI, SLOT, IUSE, REQUIRED_USE, KEYWORDS,
LICENSE, RESTRICT, PROPERTIES, SRC_URI, and dependency fields against
the plan. This also applies with `--nodeps`. If the error persists, check
the ebuild and its eclasses for declarations that vary by phase or host.
Refreshing the index leaves installed records alone.

Run `make test-live-metadata` on a trusted Gentoo checkout with Portage,
`egencache`, and `sandbox`. The [sample](../../internal/phaseproto/md5dict_live_test.go)
compares 18 fields in 24 packages per EAPI, including each EAPI’s largest
cache record. It normalizes whitespace and ignores ordering for IUSE,
INHERITED, and DEFINED_PHASES. Seven [overlay fixtures](../../internal/phaseproto/metadata_live_test.go)
compare directly with fresh Portage output. Three load the same eclass
indirectly and then directly, once per EAPI. An unguarded eclass can
contribute dependencies twice even though its name appears once in
`INHERITED`.

## Test permissions

Enable `test` in `FEATURES` to run package tests. When an ebuild sets
`RESTRICT=test`, EAPI 7 always skips `src_test`. EAPIs 8 and 9 allow
`ALLOW_TEST=network` for `test_network`. EAPI 9 also allows
`ALLOW_TEST=privileged` for `test_privileged`. If both apply, Arise
requires both permissions. `ALLOW_TEST=all` grants every exception
supported by the EAPI. A restricted package without an applicable
exception still skips tests.

With `userpriv` active, Arise skips privileged tests without explicit
permission even if the package omits `RESTRICT=test`. The exception
applies only to `src_test`. `PROPERTIES=live` leaves permissions unchanged.
Interactive builds remain unsupported.

## Repository scan

Run `make audit-repo PORTAGE_REPO=/var/db/repos/gentoo` for a static
scan. Inspect `/tmp/arise-repository-compatibility.json` for parse
errors, invalid cached dependencies, and differences between literal
`inherit` calls and the parser. The dependency check uses records whose
EAPI, ebuild digest, and recorded eclass digests match the tree. Review skipped records separately.
Conditional calls can give different lists. Check the evaluated result
in an isolated test root before treating a difference as a bug.

The Gentoo snapshot from 2026-12-14 at 17:02:21 UTC had 33,472 ebuilds
(including the `skel.ebuild` template) and 213 eclasses. All parsed.
The audit checked 86,181 dependency fields in all 33,471 package cache
records with no syntax failures or skips. All 72 sampled ebuilds matched
the reference fields. The static scan does not check dependency satisfiability.

The static inheritance scans disagreed on 4,821 ebuilds.
In a separate offline run, Arise evaluated each of those ebuilds with
`phaseproto.EvaluateMetadata`. All 4,821 sorted `INHERITED` lists matched
the names in Gentoo’s `_eclasses_` cache entries, including indirect imports.
The 121 differences in eclass files have no standalone package cache
entry and remain open. This comparison covers inheritance only.

## Switching package managers

Before relying on a rollback, keep a working static Arise binary and the
trusted key with the recovery set. Check the installed database with
`arise doctor vdb`, then run `arise doctor deps`. Compare proposed removals
with `emerge --pretend --depclean` before cleaning. Investigate unexplained
differences. See [recovery](../rescue.md) for a damaged system.

## Verify userpriv

For `RESTRICT=userpriv` and privileged phase access, build the
[guest test](../../internal/rebuild/userpriv_guest_test.go) and run it as
root in a disposable Gentoo guest with `runuser`, `sandbox`, a non-root
`portage` account, and writable `/var/tmp`. The ordinary phase must run as
the builder. The restricted phase must retain both root IDs. The other probes use
root-owned test files for setup, merge, removal, and config.

```sh
CGO_ENABLED=0 go test -c -tags=pms_guest -o privilege.test ./internal/rebuild
./privilege.test -test.v -test.run '^TestPMSGuest(Userpriv|PhaseAccess)$'
```

With `userpriv` enabled, eligible build phases drop privileges to the
`portage` account. A root-only caller directory must not strand the
worker after that switch. The [regression test](../../internal/phaseproto/protocol_test.go)
runs EAPI 8 `src_unpack` through `runuser` and `sandbox`, checks the real
and effective UIDs against the local account and creates directories in
the worker's private `HOME`.

Build as a regular user. Copy the test binary to a disposable Gentoo
guest with a `portage` account, `runuser`, `sandbox`, and writable
`/var/tmp`. Run the second command as root inside the guest.

```sh
CGO_ENABLED=0 go test -c -o phase.test ./internal/phaseproto
./phase.test -test.v -test.run '^TestPortageWorkerStartsOutsideInaccessibleCallerDirectory$'
```

Require the named test to report `PASS` and log the builder UID.
An ordinary unprivileged run skips this test and can still exit successfully.
