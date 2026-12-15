# Gentoo tree benchmarks, December 12, 2026

A Firefox query returned seven package keys on this machine. A query for
`lib` returned 2,295. The [workload generator](../../../misc/PERFORMANCE.md#find-difficult-packages-in-a-gentoo-tree)
also picked 12 exact versions using metadata from Gentoo's md5-cache.
It selected the two highest scores per metric with no repeated packages.
Scores include inactive USE branches and repeated occurrences across
dependency fields. A high score can still give a one-action plan.

The test used a Ryzen 7 PRO 4750U, the amd64 23.0 split-usr desktop
profile, 1,292 installed packages, Go 1.27.3 and Portage 3.0.82.2.
The repository timestamp was December 12 at 07:15:56 UTC.
These are local development measurements under load. A separate
[world rehearsal](TARGETED_RESCUE_2026-12-12.md#constrained-world-rehearsal)
ran in a VM on this computer. The host inputs were live. Repeat on an
idle, frozen system before setting release budgets.

## Searching by category and package name

The format `<category>/<name>` now uses the verified name index for
simple searches. An explicit filter such as installed-only still needs
the full search path. Two development binaries alternated order for five
timed pairs after a warmup. Each invocation started a new process. All
five queries produced byte-identical output across both builds.

| Query | Package keys | Before, median | After, median |
| --- | ---: | ---: | ---: |
| firefox | 7 | 42.6 ms | 19.2 ms |
| qt | 142 | 73.4 ms | 20.9 ms |
| rust | 27 | 56.4 ms | 20.5 ms |
| python | 2,090 | 310.0 ms | 24.1 ms |
| lib | 2,295 | 375.7 ms | 27.2 ms |

For comparisons against Portage, the generator uses `emerge --search
--quiet %@TERM` to match the same part of the package name and disable
fuzzy matching. Compare sorted category/package keys and exclude sets.
Portage also found three installed packages with no repository entry.
Rust added `virtual/rust`. Python added `virtual/python-cffi` and
`dev-python/ensurepip-wheels`. Arise returned 1 for an empty result
and Portage returned 0. None of these cases qualifies for a speedup.

## Indexed searches against eix

The system eix cache dated from October 8. Both tools found 142 keys
for Qt, but only one included `dev-python/pyqt6-pdf`. Comparing counts
would have missed that difference. We generated a private eix 0.36.9
index from the current repositories. All five sets of keys then matched
byte for byte, and both tools returned status 1 with no output for the
deliberate miss. The harness requires this behavior explicitly for
`search-miss` cases. Other comparisons require status zero.

| Query | Arise median | eix median |
| --- | ---: | ---: |
| firefox | 14.6 ms | 43.3 ms |
| qt | 13.9 ms | 47.9 ms |
| rust | 16.1 ms | 51.7 ms |
| python | 17.5 ms | 113.5 ms |
| lib | 17.1 ms | 96.8 ms |
| deliberate miss | 15.2 ms | 55.3 ms |

This separate run used the later `validated` build, two warmups and
11 alternating timed pairs. It measured new processes with warm caches,
excluding index construction. The guest was restoring packages. See the
[reproduction steps](../../../misc/PERFORMANCE.md#compare-the-same-searches-with-eix)
and the `eix_search` section of the [samples](../evidence/TREE_2026-12-12.json).

## Pretend plans

The [raw measurements](../evidence/TREE_2026-12-12.json) include the
workload, hashes, exit codes and wall times. Each case ran one warmup
and three alternating timed pairs with news disabled. The normalizer
compares action sets, including version, effective slot and subslot,
repository, merge type and USE reported by Portage. It does not compare
build order or prove the result will install. Nonzero exits, incomplete
plans, failed verification and differing actions disqualify a comparison.

| Metric and score | Exact version | Arise | Portage | Result |
| --- | --- | ---: | ---: | --- |
| dependency names 132 | app-office/libreoffice-25.2.7.2-r1 | — | — | Both rejected |
| dependency names 129 | media-video/vlc-4.0.0_pre20260625 | 1.002 s | 3.162 s | Matched |
| any of 16 | dev-ruby/selenium-webdriver-4.40.0 | 1.141 s | 3.736 s | Matched |
| any of 13 | app-emulation/qemu-10.2.3-r4 | 1.595 s | 6.593 s | Matched |
| required use tokens 214 | dev-python/pyside-6.11.3 | — | — | Both rejected |
| required use tokens 199 | www-servers/apache-2.4.71 | 0.877 s | 2.501 s | Matched |
| iuse 163 | app-metrics/collectd-5.12.0-r12 | 0.864 s | 2.547 s | Matched |
| iuse 122 | app-office/libreoffice-bin-25.8.4-r1 | 0.914 s | 3.073 s | Matched |
| blockers 46 | perl-core/Test-Simple-1.302.196 | 0.890 s | 2.614 s | Matched |
| blockers 34 | dev-perl/Dist-Zilla-6.32.0-r2 | — | — | Different actions |
| slot bindings 108 | sys-cluster/ceph-20.1.1-r1 | — | — | Both rejected |
| slot bindings 94 | media-video/ffmpeg-8.1.3-r1 | 0.945 s | 7.277 s | Matched |

### What the difficult cases exposed

- Both tools rejected LibreOffice. Arise encountered Wayland USE
  requirements and incompatible Qt dependencies. The exploratory
  workload limits Arise resolution to 25 seconds. A separate run with a
  longer budget reached 20 backtracks. PySide also encountered a Qt
  slot conflict. Ceph had an unsatisfied REQUIRED_USE constraint.
- Dist-Zilla first produced 119 actions in Arise and 120 in Portage.
  A shallow dependency traversal stopped at `virtual/perl-parent`, which
  still recorded `dev-lang/perl:0/5.42=` after Perl 5.44 was installed.
  Arise now checks direct active runtime bindings of dependencies reached
  in a shallow plan. It skips inactive USE branches, alternatives, foreign
  roots and unrelated packages.
- The corrected plan includes the 120 Portage actions and one extra
  update of `virtual/perl-CPAN-Meta-Requirements` from 2.143.0-r1 to
  2.145.0. Its old installed binding also names Perl 5.42. Forcing
  2.143.0-r1 during the experiment selected Perl 5.42.2 and broke
  other virtuals in the preview. The newer recipe supports Perl 5.44.

### Verification cost

A CPU profile of the LibreOffice conflict attributed 37.7% of samples to
checking whether retained dependencies mention a changed package.
The verifier now indexes changed names once per pass and checks the
bytes around each slash before comparing candidate names. It still
checks full names and handles slot-specific removals separately. The
same function accounted for 8.1% of a subsequent profile. These profiles
used different solver budgets. Their shares identify work and do not
measure a command speedup.

`BenchmarkRetainedDependencyCheck` measures only the repeated membership
check, excluding index construction. Three 300 ms samples per size used
an unchanged dependency string and unrelated changed names. With 70
names the median fell from 84.5 to 0.96 microseconds per check and
allocations dropped from one to zero. The benchmark intentionally
exercises a miss. Bucket collisions and early matches affect the cost.
The fuzzer checks the indexed filter against a plain substring scan.
