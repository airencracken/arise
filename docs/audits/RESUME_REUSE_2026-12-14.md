# Recovery after a shared directory changes

We compared master at `d3edcc3` with the development changes on Gentoo
amd64. Tests used local copies for package operations. No package changes
were made on the host.

## Merge and resume

The [0.0.67 guest](STABILIZATION_0.0.67.md) shared two of 79 archives on
resume. Its disk image was no longer available. This test reproduced the
same pattern using the first completed package from its interruption log,
logrotate. We cannot attribute every earlier miss to the same cause.

From the original 80 predecessors we copied 74 installed versions and
their recorded paths to a private root. The older Go and Arise versions
were gone. Four packages had inaccessible paths. The copy used the test
account's ownership and cleared setuid and setgid bits. We published an
initial recovery set, then used the journaled merge code with logrotate's
installed payload as a staging image. We used local test revisions and
did not rebuild logrotate from source.

1. Preserving staging directory timestamps allowed 70 of the remaining
   73 packages to reuse their archives. Only three records for `/var`
   changed.
2. We gave the staging directories fresh timestamps and repeated the
   merge. The earlier build reused **two of 73** archives. All 71 misses
   differed only in directory timestamps or sizes. There were 350 such
   records for 13 paths, including 70 for `/usr` and 51 for `/usr/bin`.
3. The revised build linked all 73 original archives. The signed manifest
   recorded the updated directory evidence for 71. We checked the inodes
   and compared every reconstructed package manifest to the earlier
   build's fresh capture, including VDB evidence and the full payload.

| Resume publication | Earlier | Revised |
| --- | ---: | ---: |
| Archives linked | 2 | 73 |
| Archive bytes linked | 44,885 | 2,201,471,022 |
| Archive bytes freshly captured | 2,201,424,221 | 0 |
| Seconds in run order | 43.021, 44.194, 43.208 | 7.642, 7.630, 7.949 |
| Median seconds | 43.208 | 7.642 |

Three paired runs used the same post-merge state and original signed set.
First position alternated. Times cover publication, including evidence
capture, verification and signing. Each published set was then read and
verified outside the timer. Byte counts measure logical archive bytes.
The signed manifest, journals and filesystem bookkeeping still need space.
A later capture can also share an identical object already in the store.

## Restore and interruption checks

We restored all 73 packages into an empty test root. All 33,404 checked
payload paths matched, comparing regular file hashes and modes, symlink
targets and absence. All 13 refreshed directory timestamps matched to
the nanosecond. Of 2,235 checked VDB paths, only GIMP's CONTENTS differed.
It omitted three consumed protected configuration updates. The original
pending files were absent in the fixture. This prevents a later update
using the same filename from inheriting stale ownership. The comparison
excluded private `.environment` files. We did not boot this root.

A separate [CLI test](../../scripts/check-parallel-resume.py) interrupted
a three-package source upgrade after the first merge. We edited one
remaining installed object before resuming. Arise reused the unchanged
package, captured the edited package again and reported both decisions.
Unit tests cover pruning earlier sets, consecutive resumes, timestamp
tampering, invalid paths, corrupt objects, VDB changes and permissions.

**Reader compatibility** is described in the [recovery guide](../rescue.md#verify-a-recovery-set).
Only sets carrying signed directory updates require schema 2. The static
0.0.67 binary and the revised binary produced byte-identical JSON from
`recover inspect-set` on the initial 74-package schema 1 set. The 0.0.67
binary rejected the signed directory field on the resumed set. The new
reader verified all 73 archives and reported the 71 updated records.

## Approval fingerprint timings

All three previews ran against 1,292 installed records. After a warm-up
per static binary, eight pairs per command alternated first position.
We compared complete JSON documents after removing timing and allocation
counters. All 24 pairs matched, including the plan and state digests.

```sh
arise --json --pretend --oneshot install app-arch/xz-utils
arise --json --pretend --oneshot install sys-apps/arise
arise --json --pretend --complete-graph --oneshot install \
  app-crypt/age dev-go/gopls dev-util/github-cli virtual/perl-CPAN-Meta-Requirements:0
```

| Preview | Earlier fingerprint | Revised fingerprint | Earlier elapsed | Revised elapsed |
| --- | ---: | ---: | ---: | ---: |
| xz-utils | 379 ms | 222 ms | 767 ms | 606 ms |
| Arise | 378 ms | 216 ms | 764 ms | 611 ms |
| Seven actions | 382 ms | 237 ms | 813 ms | 669 ms |

Values are medians. Elapsed time includes startup and Python JSON decoding.
The fingerprint column uses `resolution.state_fingerprint_ns`. A bounded
pool of up to six readers prefetches small files on large trees. A single
writer feeds the original canonical stream to SHA-256 in order. Large files
still stream. Each run reads the current contents without a persistent
cache. These warm local results do not establish cold disk performance.

### Samples in milliseconds

| Preview and build | Elapsed | Fingerprint |
| --- | --- | --- |
| xz-utils, earlier | 765.16, 740.47, 768.23, 767.91, 761.56, 788.88, 764.28, 769.95 | 378.28, 376.33, 382.58, 378.98, 373.79, 388.43, 386.75, 379.28 |
| xz-utils, revised | 596.32, 602.13, 584.8, 609.4, 593.5, 619.39, 632.18, 631.7 | 220.44, 222.69, 200.41, 220.19, 207.21, 222.76, 233.81, 234.66 |
| Arise, earlier | 775.82, 813.3, 781.6, 759.65, 768.56, 753.84, 750.56, 759.77 | 389.89, 412.91, 375.69, 379.36, 379.72, 375.75, 370.93, 377.34 |
| Arise, revised | 623.32, 667.47, 612.39, 567.72, 608.76, 622.83, 602.8, 588.1 | 221.43, 257.29, 226.97, 210.2, 209.91, 227.53, 208.35, 211.14 |
| Seven actions, earlier | 793.48, 800.76, 813.62, 812.72, 813.16, 819.55, 895.07, 806.66 | 382.71, 373.98, 376.95, 379.37, 382.01, 381.41, 428.13, 383.58 |
| Seven actions, revised | 661.36, 643.97, 679.6, 676.86, 647.73, 647.49, 728.87, 688.99 | 225.54, 237.54, 235.69, 238.05, 211.5, 206.46, 242.68, 243.89 |
