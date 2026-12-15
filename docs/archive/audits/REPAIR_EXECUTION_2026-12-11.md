# Executing the installed dependency repairs, December 11, 2026

The [projection](INSTALLED_DEPS_2026-12-11.md) predicted that 12 package
actions would clear 19 installed dependency findings. We ran those actions,
restored the packages from both recovery sets and repeated the repair.
The [measurements](../evidence/REPAIR_EXECUTION_2026-12-11.json) list the
exact versions, ELF counts, timing samples and hashes of private logs.

| State on the second copy | Installed records | Dependency findings |
|---|---:|---:|
| Reconstructed metadata | 1,292 | 19 |
| Removed eight empty virtuals | 1,284 | 5 |
| Completed four source jobs | 1,284 | 0 |
| Restored the four original packages | 1,284 | 5 |
| Restored the eight virtuals | 1,292 | 19 |
| Repeated both transactions | 1,284 | 0 |

## Inputs and limits

Bubblewrap isolated the network, processes and writable Gentoo filesystem.
Both copies used the [frozen repositories](../../audits/FROZEN_WORLD_2026-12-11.md)
read-only, the copied world and VDB, installed build tools and the cached
Getopt-Long 2.58 tarball. The copies omitted 13 unreadable helpers and
documentation files. They had no copy of the private preservation registry.
The single mapped UID could not change ownership to the portage account,
so these runs disabled userpriv inside the namespace. A setup failure now
reports its cause and records it in the build log.

The first copy used approved VDB repair plans to reconstruct 18 damaged
fields on eight packages and restore IUSE declarations for Clang and LLVM
19. The September 8 archive supplied matching repository metadata. The
second started with the same reconstructed VDB. Neither step rebuilt those
eight packages or established their historical build flags.

## Transaction and recovery checks

* We reviewed saved uninstall and source plans separately. The removals
  were the eight empty virtuals independently selected by Portage depclean.
  The source plan used `--oneshot --complete-graph --jobs 2` with the four
  package slots in the evidence. It upgraded the CPAN-Meta-Requirements
  virtual and reinstalled Getopt-Long, Module-Load and parent.
* A read-only mount at `/usr/share` stopped the first Getopt merge and
  rollback. With the journal fix, `recover rollback` replayed the same 41
  entries on the same mounts. The package record matched the original and
  all six payload checksums passed. Further builds used a writable copy of
  the parent directory with unrelated shared data mounted read-only.
* The first completed reinstall left four unowned Perl 5.42 files. The
  corrected merge keeps the old file list until it can compare the new
  image. On the second copy those four files disappeared. All six new
  objects matched CONTENTS digests and timestamps.
* We inspected both recovery sets and restored them in reverse operation
  order. The source capture covered package directories and eclasses.
  Inspection covered repository identity markers. We approved the exact
  scope mismatch in the isolated copy after checking the read-only inputs.
  Restoring absent virtuals originally failed on missing CONTENTS. Retrying
  with new-install collision checks restored all eight. The resulting
  `doctor deps` JSON matched the initial report byte for byte.
* The second copy ended with 36 committed package journals across repair,
  restore and repair. All four recovery sets remained pending verification.
  This namespace did not exercise reboot or post-boot verification.

## Runtime and planning checks

All four rebuilt records bound Perl to `0/5.44`. Perl loaded the four
modules from 5.44, and Getopt::Long 2.58 parsed an integer option.
Both repairs produced matching clean `doctor vdb`, `doctor deps` and
`--pretend revdep-rebuild` reports.

For the eight reconstructed packages and Perl, we checked the ELF headers
for 327 paths from NEEDED.ELF.2. One Python 3.9 object was relocatable.
The x86-64 dynamic loader resolved all 326 executable or shared objects
with `--list`. Python 3.9 and 3.10 imported ssl, sqlite3, zlib, ctypes,
bz2, lzma and hashlib.

Clang 14, 21 and 22 each compiled, linked and ran a C program that parsed
a URI through libsoup 2.74.3. **Clang 19 failed** with
`unknown target triple 'unknown'`. Its LLVM record enabled 19 targets,
yet `llvm-config --targets-built` was empty, `clang --print-targets`
reported none and libLLVM exported zero target initialization symbols
matching `LLVMInitialize*TargetInfo`. Matching LLVM 19 sources were absent
from the local distfile cache. Reconstructing metadata left this defect
in place.

The independent deep, newuse, complete-graph world comparison with
backtrack 20 found zero pre-existing violations for either plan. Portage
selected 131 actions. Arise selected all 131 and 24 additional reinstalls
with old phase environment markers. The comparator accepted the divergence.
Replaying the capture offline reproduced the report byte for byte.

## Missing preservation registry

Previously Arise guessed from 1,027 versioned filenames, reported 29,841
consumer edges and proposed 577 packages. The fixed commands use registered
libraries. With no registry, the query returns no matches (exit 1) and the
preview returns an empty package list (exit 0). An unreadable or malformed
registry remains an error.

| Command | Before, median | After, median |
|---|---:|---:|
| `arise info --preserved-libs` | 494.6 ms | 72.5 ms |
| `arise --pretend --json preserved-rebuild` | 5,995.0 ms | 69.2 ms |

Three measured invocations per command followed a warm-up on each build.
Times include Bubblewrap startup and output capture. The speedup comes
from avoiding an incorrect scan on a missing registry. It does not measure
a populated registry or establish that the original host needed no rebuilds.
