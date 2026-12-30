# Remote builds for Arise

**Design proposal.** The goal is to move expensive builds off a Gentoo
machine while keeping the operator’s package policy. A self-hosted builder
and a hosted service should use the same interface. Either can return
signed binary packages that the client can verify and install locally.

Today, [binary audits](../history.md#compare-binary-packages) compare cached
packages and hosted indexes. Optional inspection verifies signed GPKG metadata.
Arise can install compatible signed builds. It does not submit build jobs
or export machine state to a service.

## Start with one expensive package

Suppose Clang takes nearly an hour to build locally. A public binary matches
the enabled USE flags but replaces `-march=native` with `-march=x86-64`.
Show the recorded local settings, candidate settings, and unknown fields.
Offer a local build, a compatible public binary, or a request to a trusted
builder. Never silently lower the CPU baseline or change USE to get a hit.

Make the durable plan the build order. Give the operator a signed receipt
that can be compared with the order. The client retains control of the
installation, trust policy, rollback, and local fallback.

| Choice | Evidence to present |
|---|---|
| Local source | Effective configuration, measured compile and merge times, and expected build dependencies |
| Published binary | Origin, build ID, signature evidence, USE and compiler differences, runtime bindings, and transfer size |
| Private builder | Requested CPU and ABI, queue and build estimates, cache eligibility, and signer |
| Hosted service | The same evidence plus privacy scope, price, quota, and sharing policy |

## Choose test builds

Use [independent flag trials](../dashboard.md#preview-flag-costs) to shortlist
builds on a pinned worker. For example, run
`arise --json explore media-video/ffmpeg --cost x264 --cost x265`.
Each trial includes the exact USE arguments to replay and the resulting
actions. Two trials can change different dependencies at the same cost.

Record the repository revisions, profile, installed state, compiler settings,
and distfile cache separately. Replay each candidate in an isolated root
and compare observed build time and downloads with the forecast. Preserve
unknown estimates. Budget extra tests for pairs of flags whose effects
interact. The preview alone cannot establish that a build succeeds or
authorize submitting a job.

## Build request and receipt

1. Resolve locally. Pin repositories, profile parents, ebuilds, inherited
   eclasses, Manifests, dependency versions, subslots, and selected USE.
   Record the toolchain, CHOST, libc, ABI, CPU features, compiler flags,
   linker flags, and package-specific overrides.
2. Show an export preview. Include only required sanitized world entries,
   installed metadata, and effective configuration with its layer order.
   Exclude credentials, host paths, unrelated environment values, and
   mutable machine identity. If a required input cannot be represented
   safely, explain why and keep the build local.
3. Choose an exact-machine or portable-baseline request explicitly.
   `-march=native` refers to the target CPU. Resolve its requirements or
   reject a remote build when equivalence cannot be established. Keep
   incompatible glibc, musl, architecture, and ABI variants separate.
4. Reconstruct the plan in an isolated worker. Compare it field by field
   with the request before building. Return a useful discrepancy report
   for repository, profile, dependency, USE, CPU, and toolchain drift.
5. Build and sign each GPKG. Publish artifacts and their index atomically.
   Bind the receipt to the request and plan digests, builder identity,
   exact inputs, output digests, and observed build settings.
6. Compare the local plan, exported state, worker plan, and signed receipt.
   Recheck local drift, package policy, dependencies, signatures, and the
   entire archive before installation. Reject missing or unexpected outputs.
   Keep each plan addressable by name and digest for later diagnosis.

Include estimate snapshots and machine/sample provenance in the full plan
digest. Use a separate execution approval digest covering every input that
can change behavior. New timing observations alone should never invalidate
an approval.

## Portable state bundle

Use deterministic tar with a versioned canonical JSON manifest. Normalize
entry order, times, modes, and ownership. Hash every entry and sign the
logical uncompressed bundle digest. Default to zstd, accept plain tar,
gzip, and xz, and detect codecs from bytes. Recompression must preserve
the logical identity.

- A thin bundle contains sanitized settings, installed metadata, plans,
  input identities, and hashes. The worker must obtain those exact inputs.
- A full bundle also carries the pinned repository and profile material
  needed to reproduce resolution offline. Allow references to immutable
  objects for deduplication and eventual OCI transport.

Validate schema, sizes, expansion limits, and all paths before import.
Reject traversal, absolute paths, unsafe links, devices, duplicate or
conflicting entries, and unexpected ownership. Treat uploaded inputs and
build scripts as untrusted.

## First implementation milestones

- [ ] Round-trip one reviewed thin bundle between two disposable roots.
  Demonstrate identical resolution and explain a deliberately changed USE
  flag, CPU baseline, or provider ABI. Test that a planted secret stays out.
- [ ] Build a package through a reusable worker API. Test offline replay,
  repeat builds, concurrent publication, interruption, signature failure,
  and installation of returned packages with both Arise and Portage.
- [ ] Compare variants for a group of machines. Reuse a cached result only
  for an identical, explicitly compatible build contract. Explain rejected
  alternatives and keep a working local source fallback.
- [ ] Add authenticated remote requests, private machine profiles,
  tenant-isolated workers, quotas, accounting, and explicit cache sharing.
  Verify a single-user deployment works without a central service.
- [ ] Layer stage4 and cloud images on the same signed package outputs.
  Pin kernel, patches, modules, initramfs, command line, init system,
  services, filesystems, partitions, bootloader, and image settings in a
  separate recipe. Link tar, raw, qcow2, and cloud outputs to the same
  package inputs. Keep secrets and mutable instance data outside the image.

## Naming and design history

The provisional names were **Portage Speed Shop**, **The Binary Garage**,
and **Arise Package Customs**. The first could suggest official Portage
affiliation. No name has been selected.

Recovered from the [original P9 notes](https://github.com/airencracken/arise/blob/cc2df3f7a4b87534acd29c564043121b930de8f5/PUNCHLIST.md#L2161-L2234).
