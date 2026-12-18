# USE assertion audit

Arise checked the 15 USE references in the [review queue](pms-review.tsv).
PMS §7.3 defines `REQUIRED_USE`. [PMS 7 §8.2.7](https://projects.gentoo.org/pms/7/pms.html#x1-800008.2.7),
[PMS 8 §7.3.4](https://projects.gentoo.org/pms/8/pms.html#x1-660007.3.4)
and [PMS 9 §7.3.4](https://projects.gentoo.org/pms/9/pms.html#x1-680007.3.4)
require a failed version to be masked before any phase runs. Even an
inactive branch must use declared flags. A positive terminal requires
an enabled flag and a negated terminal requires a disabled one.

## Count immediate children

Apply sections 8.2.1–8.2.5 one level at a time. Ignore an inactive conditional
directly under a choice. Keep an explicit all-of group as one child.
It matches when none of its children impose an active requirement.
An enabled conditional with only inactive children also matches.

| Alternatives inside the operator | Enabled | Matches | Any | Exactly one `^^` | At most one `??` |
| --- | --- | ---: | --- | --- | --- |
| `a? ( b ) c` | None | 0 | Fail | Fail | Pass |
| `( a? ( b ) ) c` | None | 1 | Pass | Pass | Pass |
| `a? ( b ) c` | `c` | 1 | Pass | Pass | Pass |
| `( a? ( b ) ) c` | `c` | 2 | Pass | Fail | Fail |
| `a? ( b? ( c ) ) d` | `a` | 1 | Pass | Pass | Pass |
| `a? ( b? ( c ) ) d` | `a d` | 2 | Pass | Fail | Fail |

The [comparison matrix](DIFFERENCES.md#use-choices) records outcomes.
These counts explain the PMS reading. A yes or no from another tool
does not expose its internal count.

## From search to installation

Each row runs on EAPIs 7, 8, and 9.

| Boundary | Required checks and observations |
| --- | --- |
| Inspection and search | `TestPMSInspectRequiredUse` and `TestPMSVisibleRequiredUse` retain diagnostic records while filtering invalid choices. `TestPMSUpgradeAssertions` catches a masked upgrade even without ARCH or a loaded profile. |
| Resolution | `TestPMSUseChoices` applies the shared tables to the resolver, installed audit, and pre-phase check. `TestPMSRequiredUseMask` selects an older eligible version and rejects an exact request for the masked one. |
| Saved plans | `TestPMSUseReplay` serializes a valid plan and changes both the action and its authority record. Install, nodeps, and build-only validation reject a second match or a reference to an undeclared flag. |
| Phase entry | `TestPMSPhaseRequiredUse` records actual calls to `pkg_pretend`. The direct choice runs once. The wrapped choice leaves no marker. Other cases cover nofetch, setup, preinst, inherited metadata, batches, and restored environments. `TestPMSBuildRequiredUse` checks the build and VDB. |
| Binary packages | `TestPMSBinaryUseIndex` round-trips multiline assertions and explicitly empty USE. It rejects missing USE and undeclared flags while preserving metadata lookup. `TestPMSBinaryRequiredUse` checks GPKG preflight and installation against the archive. Rejected images leave no payload. |
| Repair | `TestPMSUseRecovery` keeps an unrelated installed violation visible and lets a helper install proceed. Rebuilding the affected package must correct its selection. |

Old indexes may omit the entire assertion. Arise can check only the
metadata supplied at lookup. It checks the archive again before install.
A missing USE record on a constrained entry now excludes that entry from
selection. An explicitly empty USE record means all flags are disabled.

## Reproduce

From Arise, run the following checks. The two comparisons need Portage
and pkgcore. The last command runs pretend operations in temporary roots.

```bash
python3 -B scripts/pms_review.py USE --require-closed
go test -count=1 ./cmd/arise ./internal/{planadapter,planvalidate,repositoryquery,packageinspect,search,resolve,phaseproto,rebuild,merge} -run 'RequiredUse|TestPMS(UseChoices|UseReplay|UseRecovery|BinaryUseIndex|UpgradeAssertions)'
make compare-use-choices
python3 -B scripts/compare_use_commands.py > use-commands.jsonl
```

From Gentooling, export the expected answers or pass a JSON Lines adapter
after `--`. The tables compute expected counts directly from the flags.

```bash
go run ./cmd/pmscheck -op required-use -export > use.jsonl
go run ./cmd/pmscheck -cases use.jsonl
go run ./cmd/pmscheck -op required-use -- /path/to/arise-pms-adapter
```

The search and index regressions failed before the fixes. Separate Go
overlays counted disabled children, omitted final-state validation,
ignored the worker rejection, or bypassed the archive check. Each change
failed its corresponding test on all three EAPIs.
