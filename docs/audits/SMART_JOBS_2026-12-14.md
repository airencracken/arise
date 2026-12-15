# Parallel build scheduling and detached recovery, 2026-12-14

## Two workers and six ebuilds

Three pairs of runs used the same development binary. Every run used a
fresh Bubblewrap root with networking disabled. The order alternated
within each pair. The timer covered the approved install command, excluding
index preparation and the separate preview. The fixture disables the
temporary space reserve for its tiny packages.

| Order | Pair 1 | Pair 2 | Pair 3 | Median |
| --- | ---: | ---: | ---: | ---: |
| Default | 16.718 s | 16.334 s | 16.044 s | 16.334 s |
| Smart jobs | 12.193 s | 12.131 s | 12.169 s | 12.169 s |

Two independent builds each slept two seconds and four one-second builds
formed a dependency chain. Each then compiled C and installed the object.
Synthetic history matched those delays. Default order started both independent
builds first. Smart jobs started the chain alongside the first independent
build. All six runs checked object headers, installed metadata and world
selections. [Raw times, launch order and model output](../evidence/SMART_JOBS_2026-12-14.json)

The model predicted 6 s versus 4 s from delays alone. Measured median wall
time fell 25.5% including startup, build phases and commits. The fixture
deliberately rewards early chain starts. It does not measure Portage,
compiler contention, noisy timing history or a real world update.

Reproduce on a Gentoo host with Bubblewrap, user namespaces, Python and GCC.

```sh
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o /tmp/arise-schedule ./cmd/arise &&
python3 scripts/check-parallel-resume.py /tmp/arise-schedule --schedule
```

## Memory budgets and overlapping builds

The resource replay compiled a small helper for each of three independent
packages. Two helpers touched 96 MiB each and the third touched 1 MiB.
Each held its allocation for two seconds and installed the recorded start
and finish times from the monotonic clock. One serial build populated the
resource cache. Reinstalls reused it with three workers and a CPU budget of
four. We cleared the disposable timing log before each run so elapsed-time
ranking could not change the result.

| Run | Wall time | Observed allocation overlap |
| --- | ---: | --- |
| Serial training | 12.370 s | None |
| 512 MiB | 6.749 s | All three |
| 160 MiB | 10.359 s | The small helper and the first large helper |

The first constrained preview estimated 98, 98 and 32 MiB. A repeat
with the final binary in a fresh root reproduced the same overlap pattern
in 12.383 s, 6.697 s and 10.318 s respectively. Worker estimates include
compilation and other phase costs. The intervals measure the helpers alone.
These replays demonstrate queue behavior, without establishing a
speedup or a bound on total host RSS. It uses the same Bubblewrap fixture
and build instructions as above. [Recorded intervals and estimates](../evidence/BUILD_RESOURCES_2026-12-14.json)

```sh
python3 scripts/check-parallel-resume.py /tmp/arise-schedule --resources
```

## Compiler slots

Run `python3 scripts/check-parallel-resume.py /tmp/arise-schedule --compilers`
with GNU Make 4.4 and Ninja 1.13 or later. Two packages build 40 and eight
objects. Make runs five waves of eight recipes separated by dependency
barriers. Ninja starts later. Each recipe waits 450 ms and compiles C.
The fixture checks every ELF object, compares recipe start and finish times,
and checks that the next phase has no stale jobserver.

In [three trials](../evidence/COMPILER_JOBS_2026-12-14.json), the four-slot
pool reached four Make jobs, then two Make and two Ninja jobs, then four
Make jobs again. A separate run without barriers let Make reuse tokens so
quickly that Ninja got its share only near the end. A slot may be delayed
until a dependency barrier or phase exit. This is a concurrency check,
not a compiler throughput comparison.

## Forecast cost

For 2,000 independent actions and four workers on a Ryzen 7 PRO 4750U,
the median time for a single forecast fell from 7.502 ms to 0.838 ms.
The heap implementation allocated about 569 kB per call versus 602 kB
before, though allocation count grew from 3,041 to 8,049. This measures
one ETA simulation, excluding history parsing and the three-way comparison.

```sh
go test -run '^$' -bench ForecastLargePlan -benchtime=500ms -count=3 -benchmem ./internal/mergehistory
```

The baseline used the same benchmark function with the original
`internal/mergehistory/forecast.go` from commit `95dfa935`.

## Mounted root recovery

A disposable copy of an extracted amd64 stage3 used a merged
`/bin -> usr/bin` tree. Moving bash, sh, gtar, tar, gmake, make and zstd
aside prevented a network-isolated, read-only Bubblewrap launch of
`/bin/sh`. A separate intact copy provided matching donor programs.
Previewing `rescue tools --from-root DIR sh tar make zstd` produced seven
actions. Approving the digest restored all seven. A fresh inspection was
clear, file comparisons passed, and the shell ran Bash 5.3.15, GNU Make
4.4.1, GNU tar 1.35 and zstd 1.5.7. Both copies came from the same stage3.
This does not establish cross-build compatibility.
