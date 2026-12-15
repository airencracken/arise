# Package Manager Specification

Arise targets full compliance for the EAPIs it executes. It currently
tests EAPIs 7, 8 and 9. None has a complete conformance audit. Use the
[Gentoo PMS](https://projects.gentoo.org/pms/) for the rules and the
[Portage compatibility matrix](PORTAGE_COMPATIBILITY_MATRIX.md) for CLI
behavior and known limitations.

## Release criteria

0.0.69 is reserved for fixes and conformance work. Publication of 0.0.70
and later is on hold pending review of all three specifications.
[7](https://projects.gentoo.org/pms/7/pms.html),
[8](https://projects.gentoo.org/pms/8/pms.html) and
[9](https://projects.gentoo.org/pms/9/pms.html) each cover EAPIs, names,
versions, repository layout, profiles, ebuild syntax, variables,
dependencies, functions, eclasses, environment, commands, merges,
unmerges and metadata caches.

Before publication, map every applicable package manager requirement to
its section and passing tests. Review exclusions with a reason and a
reference to the relevant version. An unreviewed requirement, missing
test, skipped prerequisite or unresolved violation keeps the hold in
place. Replace the publication hold in `arise-release` with the reviewed
suite once those conditions are met. Command parity, binhost trust,
rollback and switching back to Portage need separate testing.

## What the tests establish

| Requirement | Coverage | Still to check |
| --- | --- | --- |
| EAPI selection | [Worker tests](../../internal/phaseproto/protocol_test.go) reject unsupported EAPIs and a mismatch after sourcing the ebuild. | Check unsupported dependencies and repository metadata before execution. |
| Default phases and environment | The [phase suite](../../internal/phaseproto/phase_state_live_test.go) compares saved state with Portage. The release check covers helpers, image QA and multilib layouts. | Compare all phase defaults, hooks, helper options and failure paths for each EAPI. |
| [Slot dependencies, section 8.3.3](https://projects.gentoo.org/pms/9/pms.html) | [Installed bindings](../../internal/rebuild/rebuild_test.go) and [complete graph resolution](../../internal/resolve/resolve_test.go) cover named slots, implicit subslots and providers in several slots. | Check cross-root build dependencies, inactive USE branches and binary upgrades against Portage. |
| Profile and repository selection | [Configuration tests](../../internal/portage/) exercise local policy and repository precedence. | Run a wider profile migration corpus with overlapping repositories. |

For example, when a provider changes from slot `0/1` to `0/2`, a consumer
built with `:=` and recorded as `:0/1=` needs attention. A dependency on
`:*` accepts any slot. It does **not** request that rebuild. Preserving a
shared library for an existing ELF consumer is a separate operation.

## Check a change

Run the focused checks on a Gentoo test machine with Portage and a multilib
toolchain. The live comparisons require their reference tools.

```sh
go test ./internal/rebuild ./internal/resolve ./internal/planvalidate \
  -run 'SlotOperator|Subslot'
go test ./internal/phaseproto -run 'EAPI|LifecycleMatrix'
make test-live-phase-contract
```

Report a discrepancy with the EAPI, profile, minimal ebuild, selected USE
flags, expected PMS behavior and actual result. Include the relevant PMS
section. If Portage differs from the specification, record both outcomes.
Keep each requirement open until positive and negative cases pass on each
applicable EAPI.

## Switching package managers

Before relying on a rollback, keep a working static Arise binary and the
trusted key with the recovery set. Check the installed database with
`arise doctor vdb`, then run `arise doctor deps`. Compare proposed removals
with `emerge --pretend --depclean` before cleaning. Investigate unexplained
differences. See [recovery](../rescue.md) for a damaged system.
