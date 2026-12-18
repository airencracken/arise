# Arise documentation

Start with `arise --version`. For the options in that installation, use
`arise --help` or `arise COMMAND --help`. Both `man arise` and `info arise`
include examples you can use offline.

## Everyday tasks

| I want to… | Start here |
| --- | --- |
| Install Arise or preview a world update | [Installation and first commands](../README.md#install) |
| Translate a familiar Gentoo command | [Tool equivalents](tool-equivalents.md) |
| Understand a USE flag or profile | [Configuration](configuration-layout.md) and [profiles](profile-inspection.md) |
| Estimate an update or share compiler jobs | [History and scheduling](history.md) |
| Automate queries | [JSON output and exit status](json.md) |
| Review a configuration change | [Merge settings and restore backups](rescue.md#merge-and-restore-protected-configuration) |

## When something breaks

| Symptom | First check |
| --- | --- |
| Portage rejects an update | [Trace the conflict](stuck-updates.md) |
| Python or emerge cannot start | [Run the static binary](rescue.md#get-arise-without-emerge) |
| A mounted root has no working shell | [Check missing build tools](rescue.md#restore-missing-build-tools-from-a-detached-stage3) |
| An upgrade stopped midway | [Identify the interrupted operation](rescue.md#find-the-first-failing-layer) |
| A completed upgrade broke a package | [Review recovery options](rescue.md#preview-a-rollback) |
| Arise itself failed | [Collect a local bug report](bug-report.md) |

Compare [compatibility and recovery checks](../COMPATIBILITY.md), [supported behavior](compatibility/PORTAGE_COMPATIBILITY_MATRIX.md),
[measurements](performance-results.md), and [release notes](releases/README.md).
To investigate a failure, [reproduce it on a copy](testing/RESCUE_LAB.md)
or [run a small server update in a guest](testing/TEST_LANES.md#small-server-world-update).
See the [development guide](development.md) for project setup and design notes.
