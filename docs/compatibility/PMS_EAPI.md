# EAPI audit

The 30 EAPI entries in the [review queue](pms-review.tsv) cover §2.1,
chapter 7 and §7.3.1 in [PMS 7](https://projects.gentoo.org/pms/7/pms.html),
[PMS 8](https://projects.gentoo.org/pms/8/pms.html) and
[PMS 9](https://projects.gentoo.org/pms/9/pms.html).
Arise recognizes historical identifiers 0 through 9 and executes 7, 8
and 9. An unknown identifier can appear in a diagnostic. It supplies
no usable package metadata.

## Reproduce

From Arise, run the focused tests and check the recorded references.

```sh
go test -count=1 ./internal/eapi ./internal/ebuild ./internal/phaseproto ./cmd/arise \
  -run '^TestPMS(EAPIComparisons|EAPIHeaders|WorkerEAPI|EAPIEvent|WorkerStartup|IndexBoundary)$'
python3 -B scripts/pms_review.py EAPI --require-closed
```

From Gentooling, export or replay the [72 portable inputs](https://github.com/airencracken/gentooling/blob/3262e7d555af66580735be09608dcb3ae28f8f66/pmscheck/eapi.go).
The [adapter instructions](https://github.com/airencracken/gentooling/blob/3262e7d555af66580735be09608dcb3ae28f8f66/cmd/pmscheck/README.md#eapi-headers)
describe the JSON Lines format.

```sh
go run ./cmd/pmscheck -op eapi-header -export > headers.jsonl
go run ./cmd/pmscheck -cases headers.jsonl
go test -count=1 ./pmscheck/eapiaudit
```

## What the tests establish

| Requirement | Observation |
| --- | --- |
| §2.1, no operations or metadata from an unknown version | The [index test](../../cmd/arise/index_metadata_test.go) swaps headers under a master and overlay without replacing the caches. Even a matching checksum cannot authorize an unknown header. Only the supported control writes its marker. |
| §2.1, equality only | The [audit](../../internal/eapi/audit_test.go) checks production Go packages and the pinned Gentooling readers. It found three ordering comparisons in profile policy. The shared capability table now uses exact names, including the boundaries for stable flags and `package.provided`. |
| Chapter 7 and §7.3.1, isolate bad declarations | A changed EAPI, malformed slot or unexpanded dependency excludes the affected version. The refresh publishes valid siblings and drops stale entries. Unclassified worker errors and unsupported repositories preserve the previous index. |
| §7.3.1, initial value | The [startup probes](../../internal/phaseproto/startup_test.go) inject an inherited `EAPI=999`. Metadata evaluation sees an unset value or 0. Other phases see an unset value or the selected EAPI. |
| §7.3.1, physical header | The [reader tests](../../internal/ebuild/ebuild_test.go) check both a string and a file. Only the first eligible physical line counts. A malformed or empty assignment gives 0. Unknown names retain their exact spelling. |
| §7.3.1, sourced value | The [worker tests](../../internal/phaseproto/eapi_source_test.go) change the file after selection. A stale request cannot source that version even if the body resets EAPI. A later reassignment, unset or eclass change prevents metadata acceptance and phase dispatch. |

The [comparison checker](https://github.com/airencracken/gentooling/blob/3262e7d555af66580735be09608dcb3ae28f8f66/pmscheck/eapiaudit/audit.go)
follows assignments, typed direct calls and returns. Its control module
permits equality and ordinary version ordering. Injected numeric conversion,
ordering, case folding and string comparison in another package all fail
the audit. Dynamic dispatch, arbitrary container flows and shell programs
still need manual review. The worker checks explicit sets of supported names.

## Other readers

- [Search](../../internal/walker/versions_linux_test.go) watches actual cache
  opens. [Inspection](../../internal/packageinspect/eapi_test.go) and
  [repair](../../internal/vdbrepair/eapi_test.go) exercise stale or conflicting
  headers, including revalidation before a repair is applied.
- [Index queries](../../internal/ingest/eapi_test.go) cover exact lookup,
  version lists, scans, secondary indexes, legacy data and replacement.
  [Build queries](../../internal/rebuild/query_eapi_test.go) separately
  check installed records.
- A saved environment replaces the ebuild during phase replay. The worker
  checks its final EAPI. On fresh loads the file check precedes worker
  launch. It does not lock a writable repository against concurrent edits.

Run `make test-live-metadata` on Gentoo for a separate cross-check.
This run matched 72 Gentoo cache entries and seven disposable fixtures
generated with Portage. See the [header differences](DIFFERENCES.md#eapi-headers)
for the cases where the readers disagree. Full PMS compliance remains open.
