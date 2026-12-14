# Documentation

## Using Arise

- [Install and quick start](../README.md)
- [JSON reports and previews](json.md)
- [Command and tool equivalents](tool-equivalents.md)
- [When Portage cannot update world](stuck-updates.md)
- [Guided repair, Python rescue and binary packages](rescue.md)
- [Configuration and state paths](configuration-layout.md)
- [Profile inheritance and policy inspection](profile-inspection.md)
- [Package history and time estimates](history.md)
- [Supported behavior](compatibility/PORTAGE_COMPATIBILITY_MATRIX.md)
- [Bug reports](bug-report.md)
- [Man page](../arise.1) and [Info manual](../arise.texi)
- [Release notes](releases/README.md)

## Development

- [Build, architecture and conventions](development.md)
- [Test lanes](testing/TEST_LANES.md) and [coverage](testing/COVERAGE.md)
- [Compatibility contract](../COMPATIBILITY.md)
- [Search parity](eix-search-parity.md)
- [Performance methodology and results](performance-results.md)
- [Release workflow](../misc/RELEASE.md)
- [Architecture decisions](adr/README.md)
- [Open work](../PUNCHLIST.md) and [design constraints](planning/README.md)
- [Shared library boundary](library-roadmap.md)

## Acceptance procedures and evidence

The [fresh-stage3 runbook](fresh-stage3.md) and
[Handbook addendum](handbook-addendum.md) describe experimental installation
and validation procedures. The full fresh-stage3 run remains deferred.

- [Rescue effort benchmarks and checks](audits/RESCUE_EFFORT_2026-12-14.md)
- [Temporary Python launchers and world rehearsals](audits/BOOTSTRAP_2026-12-14.md)
- [Historical stage3 rescue trials](audits/HISTORICAL_RESCUE_2026-12-14.md)
- [Coordinated USE changes and recovery across reboots](audits/USE_AND_REBOOT_2026-12-14.md)
- [Resume archive reuse and plan fingerprint timings](audits/RESUME_REUSE_2026-12-14.md)
- [Guided repair, rollback and world previews](audits/GUIDED_RESCUE_2026-12-14.md)
- [Command comparisons and recovery previews](audits/COMMAND_AUDIT_2026-12-11.md)
- [Python rescue, binary compatibility and extraction timings](audits/RESCUE_2026-12-11.md)
- [Machine-readable evidence](evidence/README.md)

Run `./support/check-docs.sh` after documentation changes. It checks local
links, Bash syntax, whitespace, Info compilation and man-page lint. Optional
tools report skips; external URLs are not checked. The Go suite also checks
CLI examples, versions, schemas and compatibility contracts.
