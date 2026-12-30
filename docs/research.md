# Research and findings

## Which packages changed without a version bump?

A recipe can gain an install-time dependency while the package version
stays the same. To see which installed versions have a different recipe,
start with a fresh index and run one of these read-only checks.

```sh
arise sets @changed-deps
arise --json sets @changed-deps
arise sets --tui @changed-deps
```

For an update preview, run `arise -puD --changed-deps --with-bdeps=n @world`.
Use `--with-bdeps=y` to include build dependencies. The set scans installed
versions. The preview follows the requested update graph. A match alone
doesn’t tell you whether a rebuild will fix a problem.

[Compare the set and the resolver flag](compatibility/DIFFERENCES.md#does-the-resolver-flag-behave-the-same-way)
on eight packages, including three controls. Run `make compare-changed-deps`
from a checkout on a Gentoo host with Portage and pkgcore installed.

## How much work does an update take?

[Read the measurements](performance-results.md) for elapsed time,
manual edits, and the number of decisions in scripted repairs. Compare
the package actions before comparing durations. A faster plan that skips
a requested upgrade answers a different question.

## What does a passing check cover?

The [compatibility guide](../COMPATIBILITY.md) separates PMS conformance,
Portage interoperability, and recovery guarantees. The
[disagreement matrix](compatibility/DIFFERENCES.md) records cases where
the tools give different answers and explains how to reproduce them.
