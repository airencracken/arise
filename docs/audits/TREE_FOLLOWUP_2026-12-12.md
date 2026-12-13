# Following up the Gentoo tree benchmarks

These December 12 development tests revisit the [earlier differences](TREE_BENCHMARKS_2026-12-12.md).
The [samples and proposals](../evidence/TREE_FOLLOWUP_2026-12-12.json) include
the blocked requests and the separate successful previews. The host was
in use throughout. These are exploratory timings on a Ryzen 7 PRO 4750U.

## Indexed search and installed packages

Default search now checks the installed database alongside the repository
index. A removed recipe no longer hides its installed package. The VDB
supplies the description, slot and installed versions for an absent key.
The default display says there is no version in the index. Search still
prefers repository metadata when a key exists in both places, even when
a filter excludes the repository record.

Using the six generated search cases with Portage 3.0.82.2, all five
nonempty sorted key lists matched. The two missing Python keys and
`virtual/rust` accounted for the change. The deliberate miss still
returned 1 in Arise and 0 in emerge. The benchmark therefore exited 1
and excluded the miss from timing claims.

| Query | Default keys | Arise default | Index keys | Arise repo-only | eix |
| --- | ---: | ---: | ---: | ---: | ---: |
| firefox | 7 | 15.9 ms | 7 | 11.8 ms | 36.4 ms |
| qt | 142 | 14.1 ms | 142 | 12.2 ms | 38.4 ms |
| rust | 28 | 15.0 ms | 27 | 13.3 ms | 41.3 ms |
| python | 2,092 | 15.7 ms | 2,090 | 14.6 ms | 69.2 ms |
| lib | 2,295 | 18.3 ms | 2,295 | 14.2 ms | 70.9 ms |
| miss | 0 | — | 0 | 13.5 ms | 38.8 ms |

The default run used the development binary named `fast` with one warmup
and three pairs. The repo-only run used the later `arise` build, two
warmups and eleven pairs. It used `--search-repo-only` against the same
fresh private eix 0.36.9 index as the earlier test. All six cases agreed.
Timings are medians for new processes with warm caches. The two runs
have different input scopes and were timed separately.

## Three blocked installs

An installed package can still require its old subslot when a new
package pulls in a new one. Arise now tries a separate preview including
reverse dependencies. When several packages need compatible USE settings,
it can test multiple policy lines together. An alternative must pass
dependency resolution and the independent impact audit. The original
command remains blocked. No alternative is automatically approved.

| Exact target | Blocked request | Confirmed preview | Policy lines |
| --- | --- | ---: | ---: |
| dev-python/pyside-6.11.3 | Installed KDE and Qt consumers still used Qt 6.11.2 | 27 actions | 0 |
| app-office/libreoffice-25.2.7.2-r1 | GTK and Mesa needed Wayland support, minizip-ng needed compat | 85 actions | 3 |
| sys-cluster/ceph-20.1.1-r1 | Neither supported Python target was enabled | 129 actions | 90 |

Each row started with `arise --pretend --json install '=CATEGORY/PF'`.
For each proposal the test created a fresh private copy of /etc/portage,
placed the suggested lines in a separate package.use file, and reran the
same request with `--update --complete-graph`. All three returned success
and matched the predicted action count, with zero removals. The audit
still reported 34 pre-existing issues. This exercise did not build these
three plans or compare their speeds with rejected emerge plans.

PySide can be rechecked directly with
`arise --pretend --update --complete-graph install '=dev-python/pyside-6.11.3'`.
On this snapshot the corresponding emerge preview still failed with Qt
slot conflicts. For LibreOffice, a direct USE conflict caused unrelated
Rust alternatives to consume the backtracking budget. The same blocked
target went from 20 rewinds to three. Single observations of resolver
time were 21.26 s and 4.41 s respectively.

Ceph illustrates why the full policy matters. Its alternative enabled
`python_targets_python3_12` for Ceph and 89 dependencies. These package
rules are broad and can affect future upgrades. Review the complete
list and alternatives before changing a real configuration. The search
does not establish that this is the smallest change.

## Dist-Zilla after the Perl repairs

An offline Bubblewrap root used a private VDB, Portage configuration,
Perl installation and build directories. System tools and repositories
were read-only. Private Portage state and unrelated unreadable files
were omitted. Initial setup attempts exposed missing sandbox settings,
a read-only parent directory and a missing GCC linker configuration.
After correcting the copy, resume skipped the committed Getopt-Long
build. All four Perl package transactions committed. The failed merge
had rolled back. The other 17 cleanup candidates remained installed.

Installed runtime findings fell from 39 to 34. The comparator reported
`equivalent-valid` for `=dev-perl/Dist-Zilla-6.32.0-r2`, with 119 actions
and the same 34 pre-existing issues on both sides. Before the repairs,
Arise had included a CPAN-Meta-Requirements update missing from Portage's
plan. One warmup and three alternating pairs in the repaired copy gave
median times of **925 ms for Arise and 3,190 ms for emerge**. The tools
encode actions differently, so the normalized output hashes can differ
even when the action comparator finds no differences.

## World alternatives

The [earlier rehearsal](TARGETED_RESCUE_2026-12-12.md#constrained-world-rehearsal)
held Firefox and Go. The solver can now try explicit build consumers in
combination with holds for separate runtime problems. It ranks solutions
by policy changes, removals, holds and action count, in that order.

With the original configuration, `arise solve @world` found a 73-action
world stage including Go 1.27.5 and gopls 0.24.0, holding only Firefox.
The active testing keyword still named `sci-misc/llama-cpp`. In a private
copy, accepting the pending move to `sci-ml/llama-cpp` made version 1.1.1
eligible. The first solution then had **95 world actions with no version
holds**, including OpenMP 23.1.6 and Firefox 153.9.0. Both solutions
explicitly request `dev-go/gopls:0` with `@world` and assume the earlier
17 removals and four Perl repairs. Those stages require separate review.
The [follow-up rehearsal](WORLD_REHEARSAL_2026-12-13.md) built, booted
and rolled back the 95-action plan. The 73-action plan remains a
projection. The host rescue report matched the earlier
baseline byte for byte.
