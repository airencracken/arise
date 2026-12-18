# Source downloads

Use `arise --fetchonly category/package` to verify sources without
building. Check `arise info --value DISTDIR` for the destination.
If manual acquisition is required, follow `pkg_nofetch` and repeat the
command with the file in place. For `original.tar -> saved.tar`, put
`saved.tar` in DISTDIR.

## Which name goes where

| Location | Name used for the example above |
| --- | --- |
| Origin | Original URL including its path and query |
| Explicit `mirror://group/project/original.tar` | `project/original.tar` under the named group's base URL |
| Implicit mirror | `saved.tar` in the mirror's layout |
| Manifest and DISTDIR | `saved.tar` |

A mirror restriction disables implicit lookups. A fetch restriction
also blocks automatic downloads. In EAPIs 8 and 9, `fetch+` permits
a particular URI and `mirror+` also permits implicit mirrors for the
file. Other restricted origin URLs remain blocked.

See [PMS 7 §8.2.10](https://projects.gentoo.org/pms/7/pms.html#x1-830008.2.10)
and [§8.2.8](https://projects.gentoo.org/pms/7/pms.html#x1-810008.2.8),
[PMS 8 §7.3.2](https://projects.gentoo.org/pms/8/pms.html#x1-640007.3.2)
and [§7.3.6](https://projects.gentoo.org/pms/8/pms.html#x1-680007.3.6),
[PMS 9 §7.3.2](https://projects.gentoo.org/pms/9/pms.html#x1-660007.3.2)
and [§7.3.6](https://projects.gentoo.org/pms/9/pms.html#x1-700007.3.6).

## Test the requests

The [fetch-only tests](../../cmd/arise/fetch_requests_test.go) run 14
Gentooling fixtures per EAPI. They log every HTTP request on loopback
and compare the resulting filenames and bytes with an independent
expectation. A mirror can return 404 or the right length with a bad
digest. No failed file may be published. Arise checks hashed and flat
mirror paths in a fixed order. Other managers may choose a different
layout, order, or retry count.

The tests reproduced two problems. When the action omitted an implicit
architecture flag, `--fetchonly` could contact both mirror and origin
despite `amd64? ( fetch )`. Fetch-only now uses the same target ARCH
as a build for both source selection and restrictions. The Manifest
planner also rejects selective prefixes in an inactive EAPI 7 branch
before making any request. Three more cases check an implicit arm64
target with an opposing `!arm64?` branch.

A separate [HTTP regression](../../internal/fetch/representation_test.go)
guards archive bytes. Automatic gzip decoding changed a 41-byte distfile
to 16 bytes before verification. Arise requests identity encoding and
still verifies the Manifest size and digest.

## Reproduce

```sh
go run github.com/airencracken/gentooling/cmd/pmsfetch > fetch.jsonl
go test -v -count=1 ./cmd/arise -run '^TestPMSFetch'
go test -count=1 ./internal/fetch -run '^Test(PMS|HTTPDistfileRepresentation)'
python3 -B scripts/pms_review.py FETCH --require-closed
```

In separate temporary Go overlays, the 42 fixtures detected each
deliberate fault in every EAPI.

| Fault | Cases that failed |
| --- | ---: |
| Ignore selected USE flags | 3 |
| Drop origin query strings | 9 |
| Ignore arrow targets | 39 |
| Replace explicit mirror paths with the saved name | 6 |
| Query implicit mirrors with the original name | 11 |
| Ignore mirror restrictions | 18 |
| Accept a failed digest check | 9 |

For a [tree-wide comparison](PMS.md) with Portage, run
`make test-live-source-groups PORTAGE_REPO=/var/db/repos/gentoo`.
This checks metadata and Manifest selection without contacting public
mirrors.
