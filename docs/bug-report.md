# Bug reports

## Find existing Gentoo reports

Search public Gentoo Bugzilla for a package that failed to build. Use a
version to put reports naming that exact version first among the most
recent matches. Other reports can be about different versions or problems.

```sh
arise bugs x11-libs/gtk+-2.24.33-r4
arise bugs --all --limit 50 x11-libs/gtk+
arise bugs --all --search changed-deps
arise bugs --all --comments '@changed-deps'
arise bugs 739908
```

Package and text searches show the latest 20 open matches by update time.
Use `--limit` from 1 to 100. Include closed reports with `--all` when
checking for duplicates. Bug numbers always include closed reports.
Title and comment searches take literal text of at least three characters.
Comment searches can take a minute. Follow the link to read the discussion.

By default a failed source build prints a suggested lookup and makes no
Bugzilla request. To check automatically for that run, put `--check-bugs`
before `install`. Arise checks one failed source build, waits up to four
seconds, and shows up to three possible matches. The original failure
and exit status stand even if the lookup fails.

Package searches send the category and package name to bugs.gentoo.org.
Version ranking stays local. A package name can reveal private software,
so review the name before searching.
Explicit text and ID searches send the supplied term or number. Arise
never sends logs, files, or build settings and never posts to Bugzilla.

## Collect a local Arise report

`arise bug-report` creates a private local directory containing `report.md`
and `report.json`. It never uploads data, opens an issue, or contacts a remote
service.

```sh
arise bug-report --output arise-bug-report
```

Review both files before sharing them. To additionally create a deterministic
archive:

```sh
arise bug-report --output arise-bug-report \
  --archive arise-bug-report.tar.zst
```

Use `--package category/package` to associate an explicit package and
`--log PATH` to include a specific durable package log. Log collection is
bounded to 1 MiB per file. The default `--latest-failure` behavior includes
the latest interrupted package log when one exists.

The collector uses an allowlisted schema. It does not copy the process
environment or arbitrary Portage configuration. Usernames, the home path,
hostname, URL credentials and queries, and values labeled as passwords,
tokens, secrets, cookies, authorization, or proxies are redacted before either
output format is produced. Output directories use mode `0700`; files and
archives use `0600`. Existing output is never overwritten.

The machine-readable contract is
[`bug-report-v1.schema.json`](schemas/bug-report-v1.schema.json).

Collection is read-only. Missing optional state is omitted, while malformed
resume, journal, log, or filesystem state produces a visible warning and marks
the report incomplete.

For resolver failures, create a separate privacy-reviewed trace while resolving:

```sh
arise --pretend --save-resolver-trace resolver-trace.json @world
```

The trace file is created with mode `0600`, is never overwritten, and contains
only bounded resolver decisions and redacted diagnostics. Review it before
attaching it alongside a bug report.

To embed it directly after review:

```sh
arise bug-report --output arise-bug-report \
  --resolver-trace resolver-trace.json
```

The importer strictly decodes and semantically validates the trace, applies the
redactor again, and fails before publishing any report when the trace is
malformed. The embedded trace appears in `report.json` and therefore in the
deterministic archive as well.
