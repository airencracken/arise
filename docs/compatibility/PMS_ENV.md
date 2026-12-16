# Phase environment audit

The 17 ENV references in the [review queue](pms-review.tsv) cover what an
ebuild can read and what a child process inherits. The ebuild EAPI decides
which variables are exported. Each test deliberately uses a different
profile EAPI.

| Ebuild | Profile | Package identity and profile controls | Ordinary profile settings |
| --- | --- | --- | --- |
| 7 | 9 | Exported | Exported |
| 8 | 7 | Exported | Exported |
| 9 | 8 | Shell only | Exported |

See [PMS 7 §11.1](https://projects.gentoo.org/pms/7/pms.html#x1-10900011.1),
[PMS 8 §11.1](https://projects.gentoo.org/pms/8/pms.html#x1-10900011.1)
and [PMS 9 §11.1](https://projects.gentoo.org/pms/9/pms.html#x1-11100011.1).
`HOME`, `TMPDIR`, `BROOT`, `SYSROOT` and `ESYSROOT` stay exported.

## What the probes check

- **Profile values (§5.3.2)**. A child sees a copy made before the
  original variable changes, including spaces. A defined empty value
  survives. A name listed in `ENV_UNSET` disappears from both the initial
  shell and the child. If the list hides `USE_EXPAND` itself, its members
  still follow the ebuild’s export rules.
- **Inheritance (§7.4)**. A nested eclass sees its own name, then the
  outer name returns. Outside inheritance `ECLASS` is absent and
  `INHERITED` records both names. EAPI 9 keeps `ECLASS`, `INHERITED`
  and `DEFINED_PHASES` out of child processes.
- **Phase entry (§11.1)**. Six phases from setup through install check
  package identity, phase names, root exports and prohibited inputs.
  An external `doins` must write the expected bytes into the private
  image even when `ED` is hidden from ordinary child processes.
  Existing [phase tests](../../internal/phaseproto/profile_environment_test.go)
  also cover pretend, nofetch, test, install hooks, config, info and
  restored removal hooks.

## Repeat the checks

```sh
go test -count=1 ./internal/phaseproto -run 'TestPMS(EnvironmentCorpus|PhaseBoundary|DirectEnvironmentUnset|MagicEclassVariables|ProfilePhaseEnvironment|ProfileRestoredEnvironment|ExternalCommands)'
go run github.com/airencracken/gentooling/cmd/pmsenv > environments.jsonl
python3 -B scripts/pms_review.py ENV --require-closed
```

Gentooling exports eight independent ebuilds per EAPI. All 24 passed
in one worker per sequence and again with a fresh worker per phase.
The 72 new required cases include the same 48 batch and split runs and
24 worker checks. EAPI 7 passed on Bash 4.2, 5.0 and 5.3. EAPI 8 passed
on Bash 5.0 and 5.3. EAPI 9 passed on Bash 5.3.

The [tool comparison](DIFFERENCES.md#phase-environments) records the
external results. These tests stop at a temporary image.

The [worker regressions](../../internal/phaseproto/environment_boundary_test.go)
also exercise direct requests and saved environments. Before the fixes
they reproduced an absent empty `A`, visible `DESTTREE` and `INSDESTTREE`,
an exported `SLOT` while sourcing an EAPI 9 ebuild, and leaked expansion
groups. The `SLOT` check enforces Arise’s own consistency during sourcing.

Four temporary mutations broke nested eclass identity, removed `BROOT`
from the child environment, hid the ordinary profile copy and made
`doins` return success without writing the file. Each mutation failed its
corresponding batch probe on all three EAPIs.
