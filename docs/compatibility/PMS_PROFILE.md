# Profile policy audit

The 17 PROFILE references in the [review queue](pms-review.tsv) cover
parent profiles, system packages, and effective USE. The [portable corpus](pms-profile-inputs.jsonl)
has 25 cases each for EAPIs 7 and 8 and 26 for EAPI 9. All 76 pass in
Arise and Gentooling. The
[profile stacking audit](PMS_STACK.md) explains how variable references
expand before package policy is applied.

## Which repository owns the parent?

The selected profile inherits `base:family/root` from another repository.
The intervening `family/eapi` deliberately disagrees with `profiles/eapi`.
With no explicit parent EAPI, the owning repository supplies the default
only when its top-level EAPI supports inheritance. Top-level 7 and 8
give the parent EAPI 0. Top-level 9 gives it 9. An explicit parent
EAPI wins. The fixtures require rejection of unsupported EAPIs in the
owner, parent, or leaf.

See [PMS 7 §5.2.2](https://projects.gentoo.org/pms/7/pms.html#x1-450005.2.2),
[PMS 8 §5.2.2](https://projects.gentoo.org/pms/8/pms.html#x1-450005.2.2)
and [PMS 9 §5.2.2](https://projects.gentoo.org/pms/9/pms.html#x1-460005.2.2).
For §5.2.6 the unstarred `cat/legacy` never enters the system set.
Removing `cat/base` leaves its starred entry intact. Removing and
re-adding a starred package restores it.

## Which flags survive?

For a visible package, replace every stable keyword with its testing
counterpart and recheck visibility. Only a package that would become
invisible receives stable-only settings. This includes a package admitted
solely by a stable keyword from a different architecture.

The fixtures exercise §5.2.10, stable defaults in EAPI 9 §5.2.11 and
algorithm 5.1. A package rule disables `ordinary`. Stable EAPI 9 defaults
disable `drop` and replace `stable` with `leaf`. A child removes a parent
mask on `restored`. A flag that is both forced and masked stays off.
The Arise adapter compares the inspection report with the effective
system set and checks direct and indexed USE queries for all 11 flags.

## Removing an inherited package rule

Suppose the parent has `cat/pkg global` in `package.use`. In the child,
`-cat/pkg global` removes every earlier copy of that line. This can
restore an earlier default. In contrast, `cat/pkg -global` explicitly
disables the flag. If your profiles must also work with Portage or
pkgcore, use the latter form when disabling a flag is your intent.

This is Arise’s reading of [PMS §5.2.5](https://projects.gentoo.org/pms/9/pms.html#simple-linebased-files).
We apply the list rule before matching package atoms. The flag decisions
within a surviving rule still follow their own precedence. The [shared reader](https://github.com/airencracken/gentooling/blob/b7365990b8a16f20103ffd794c09f55d1e0919d0/profile_lines.go)
preserves the order of the remaining layers. It compares lines before
splitting fields, so internal whitespace and flag order matter.

The [Arise regression](../../internal/portage/profile_lists_test.go)
replays a parent on both sides of a removal. A later copy survives.
The profile report shows the surviving rules and retains every source
line in the explanation. A separate local override can remove that copy.

## Repeat the checks

```sh
go test -count=1 ./cmd/arise-pms-adapter -run '^TestPMSProfilePolicy$'
go test -count=1 ./internal/portage -run '^TestPMSPackageRuleRemoval$'
go run github.com/airencracken/gentooling/cmd/pmscheck -cases docs/compatibility/pms-profile-inputs.jsonl
python3.14 -B scripts/compare_profile_policy.py > comparison.json
python3 -B scripts/pms_review.py PROFILE --require-closed
```

Four temporary mutations of the original 54 cases detected incorrect
inheritance (3 failures), legacy system entries (45), omitted stable
defaults (10), and treating every visible package as stable (15).
See the [tool comparison](DIFFERENCES.md#profile-policy) for the 67
supported profiles. The nine rejection cases are internal checks only.
