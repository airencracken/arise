# Releasing Arise

Cross-repository release preparation, verification, publication, asset upload,
and overlay generation are owned by
[`arise-release`](https://github.com/airencracken/arise-release).

This repository retains only its intrinsic build and verification primitives:

```sh
make deps VERSION=x.y.z
make test-vendor-artifact VERSION=x.y.z
```

`make static` reports the stripped executable size. Linux amd64 builds also
show the change from 0.1.12 (28,897,440 bytes) and warn above 5% growth.
Record the size in the release notes. After publication, update the baseline
and version in `scripts/report-binary-size.sh` and its test.

The final live-system installation is always a separate manual canary.

Before publication, the release tool must also pass `make test-live-self-host`
against its staged source ebuild and verified distfiles. This uses Arise's own
rebuild driver in a disposable root, in addition to Portage's packaging checks.
The ledger's `self_host_verified` field records that gate.
`make test-live-phase-contract` requires the EAPI 7/8/9 Portage comparisons,
archive finalization comparisons, and completion and executable QA regressions
first. Missing reference prerequisites fail that lane.
The same lane checks profile library layouts under EAPI 7/8/9, both Gentoo
multilib directory conventions, and a real 32-bit consumer link.
