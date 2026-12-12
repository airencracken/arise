#!/usr/bin/env python3
"""Compare read-only CLI workloads. Never update a repository, index, or VDB."""
import argparse
import hashlib
import json
import re
import statistics
import subprocess
import tempfile
import time
from pathlib import Path


def history_log(path):
    with path.open("w") as out:
        for i in range(10000):
            start = 1700000000 + i * 30
            cpv = "app-editors/nano-9.2" if i % 100 == 0 else f"app-misc/item-{1 + i % 211}"
            print(f"{start}:  >>> emerge (1 of 1) {cpv} to /", file=out)
            print(f"{start + 18}:  ::: completed emerge (1 of 1) {cpv} to /", file=out)


def normalize(group, name, output):
    if group == "search" and name in ("base", "arise", "emerge"):
        return sorted(re.findall(r"^(?:\*|\[[A-Z ]+\])\s+([^\s/]+/\S+)", output, re.M))
    if group == "exact" and name == "pquery":
        return [line.split("/")[-1] for line in output.splitlines()]
    if group == "keywords":
        if name == "pk":
            return re.findall(r"^9\.2\s*│\s*([+~-])\s*│", output, re.M)
        flags = output.split()
        return [mark for flag, mark in (("amd64", "+"), ("~amd64", "~"), ("-amd64", "-")) if flag in flags]
    if group == "repos":
        return sorted(output.split())
    if group == "owner":
        return sorted(row.split(": ", 1)[0] for row in output.splitlines())
    if group == "history":
        if name in ("base", "arise"):
            doc = json.loads(output)
            if doc["matched"] != 100 or any(
                e["duration_seconds"] != 18 or e["status"] != "completed"
                or e["cpv"] != "app-editors/nano-9.2" for e in doc["events"]
            ):
                raise ValueError("incorrect Arise history")
            return [e["package"] for e in doc["events"]]
        return re.findall(r">>> (app-editors/nano)(?:-9\.2|:)", output)
    return sorted(output.splitlines())


def measure(group, commands, rounds):
    times = {name: [] for name in commands}
    results = {}
    order = list(commands)
    for i in range(rounds + 1):
        for name in order:
            start = time.perf_counter_ns()
            run = subprocess.run(commands[name], capture_output=True, check=True, timeout=120)
            ms = (time.perf_counter_ns() - start) / 1e6
            rows = normalize(group, name, run.stdout.decode())
            if not rows or rows != results.setdefault(name, rows):
                raise ValueError(f"{group}/{name} produced empty or unstable output")
            if i:
                times[name].append(round(ms, 3))
        order = order[1:] + order[:1]
    return {name: dict(ms=values, median_ms=statistics.median(values),
                       count=len(results[name]), agrees=results[name] == results["arise"],
                       sha256=hashlib.sha256("\n".join(results[name]).encode()).hexdigest())
            for name, values in times.items()}


def check_rescue(report):
    """Paired warm-run targets against the build at 5a018c6."""
    failures = []
    for group, maximum in (("state", 0.5), ("history", 0.9)):
        rows = report[group]
        if not all(row["agrees"] for row in rows.values()):
            failures.append(f"{group}: normalized output differs")
        ratio = rows["arise"]["median_ms"] / rows["base"]["median_ms"]
        if ratio > maximum:
            failures.append(f"{group}: {ratio:.3f} times baseline exceeds {maximum}")
    if failures:
        raise SystemExit("\n".join(failures))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("base", "arise", "db"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--rounds", type=int, default=5)
    parser.add_argument("--pkgcraft", action="store_true", help="also run pk on Gentoo Nano 9.2")
    parser.add_argument("--only", help="comma-separated workload names")
    parser.add_argument("--check-rescue", action="store_true",
                        help="require matching output and meet the 5a018c6 state and history budgets")
    args = parser.parse_args()
    if args.check_rescue and (args.rounds < 9 or
                              (args.only and not {"state", "history"} <= set(args.only.split(",")))):
        parser.error("--check-rescue requires state,history and at least nine rounds")
    if args.rounds < 1:
        parser.error("need at least one measured round")
    with tempfile.TemporaryDirectory() as folder:
        log = Path(folder) / "emerge.log"
        history_log(log)
        tests = {
            "versions": ("installed --versions", {"qlist": "qlist -ICv"}),
            "state": ("state installed-cpv", {"qlist": "qlist -ICv"}),
            "match": ("installed --match dev-lang/python", {"equery": "equery -C list -i dev-lang/python"}),
            "best": ("installed --best dev-lang/python", {"portageq": "portageq best_version / dev-lang/python"}),
            "owner": ("installed --owner /bin/nano", {"qfile": "qfile -Cv /bin/nano"}),
            "search": ("search firefox", {"qsearch": "qsearch -CN firefox", "eix": "eix --only-names firefox",
                                          "emerge": "emerge --color=n --search firefox"}),
            "arch": ("info --value ARCH", {"portageq": "portageq envvar ARCH"}),
            "repos": ("info --repositories", {"portageq": "portageq get_repos /"}),
            "path": ("info --repo-path gentoo", {"portageq": "portageq get_repo_path / gentoo"}),
            "ebuild": ("query --ebuild app-editors/nano", {"equery": "equery -C which app-editors/nano"}),
            "best_visible": ("query --best-visible www-client/firefox",
                             {"portageq": "portageq best_visible / ebuild www-client/firefox"}),
            "exact": ("--search-only-names --exact search www-client/firefox",
                      {"pquery": "pquery --no-version www-client/firefox"}),
            "history": ("history --log LOG --limit 0 --json app-editors/nano",
                        {"genlop": "genlop -n -f LOG -l app-editors/nano",
                         "qlop": "qlop -Cmt -f LOG app-editors/nano",
                         "emlop": "emlop log -F LOG -s m -e app-editors/nano"}),
            "visible": ("query --all-best-visible", {}),
        }
        if args.pkgcraft:
            tests["keywords"] = (
                "query --metadata=KEYWORDS =app-editors/nano-9.2::gentoo",
                {"portageq": "portageq metadata / ebuild app-editors/nano-9.2 KEYWORDS",
                 "pk": "pk --color never pkg showkw -a amd64 --repo /var/db/repos/gentoo =app-editors/nano-9.2"},
            )
        if args.only:
            tests = {name: tests[name] for name in args.only.split(",")}
        report = {}
        for group, (args_text, refs) in tests.items():
            commands = {name: [binary, "--db", args.db, "--color=n", *args_text.split()]
                        for name, binary in (("base", args.base), ("arise", args.arise))}
            commands.update({key: value.split() for key, value in refs.items()})
            for command in commands.values():
                if "LOG" in command:
                    command[command.index("LOG")] = str(log)
            report[group] = measure(group, commands, args.rounds)
        print(json.dumps(report, indent=2))
        if args.check_rescue:
            check_rescue(report)


if __name__ == "__main__":
    main()
