#!/usr/bin/env python3
"""Measure process startup through publication on an isolated, generated repository."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time


def run(binary, root, repo, db):
    command = [binary, "--db", db, "--repo", repo, "--portage-config-root",
               root / "etc/portage", "index"]
    start = time.monotonic_ns()
    with tempfile.TemporaryFile() as log:
        with subprocess.Popen(command, stdout=log, stderr=subprocess.STDOUT,
                              env=dict(os.environ, ROOT=str(root), PORTAGE_CONFIGROOT=str(root))) as child:
            _, status, usage = os.wait4(child.pid, 0)
            child.returncode = os.waitstatus_to_exitcode(status)
        elapsed = time.monotonic_ns() - start
        log.seek(0)
        output = log.read().decode()
    if child.returncode:
        raise RuntimeError(output)
    return dict(ms=round(elapsed / 1e6, 3), cpu_ms=round((usage.ru_utime + usage.ru_stime)*1000, 3),
                maxrss_kib=usage.ru_maxrss, blocks_in=usage.ru_inblock, blocks_out=usage.ru_oublock,
                summary=output.splitlines()[-1])


def measure(binary, count):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        repo = root / "repos/gentoo"
        cache = repo / "metadata/md5-cache/app-misc"
        for path in (cache, repo / "profiles", root / "etc/portage/repos.conf"):
            path.mkdir(parents=True)
        (repo / "profiles/repo_name").write_text("gentoo\n")
        (root / "etc/portage/repos.conf/test.conf").write_text(f"[gentoo]\nlocation = {repo}\n")
        payload = "EAPI=8\nSLOT=0\nLICENSE=MIT\nKEYWORDS=amd64\nDESCRIPTION=fixture\n"
        for i in range(count):
            (cache / f"demo{i}-1").write_text(payload)
        results = {}
        for case in ("empty_index", "unchanged", "one_changed"):
            if case == "one_changed":
                (cache / "demo0-1").write_text(payload.replace("fixture", "new fixture"))
            results[case] = run(binary, root, repo, root / "db")
            changed = {"empty_index": count, "unchanged": 0, "one_changed": 1}[case]
            expected = f"({changed} changed, {count-changed} unchanged, 0 removed)"
            if not results[case]["summary"].endswith(expected):
                raise RuntimeError(results[case]["summary"])
        return results


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arise", required=True, type=Path)
    parser.add_argument("--count", type=int, default=2000)
    parser.add_argument("--rounds", type=int, default=5)
    args = parser.parse_args()
    if min(args.count, args.rounds) < 1:
        parser.error("count and rounds must be positive")
    print(json.dumps([measure(args.arise.resolve(), args.count) for _ in range(args.rounds)], indent=2))
