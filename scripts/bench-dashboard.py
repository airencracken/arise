"""Measure actual dashboard key-to-screen latency on a synthetic Gentoo root.

Build with make build tui. Requires Bubblewrap, pyte, and Python 3.11+.
The cold measurements include starting a new process and sandbox, without
dropping the host filesystem cache. All interactive runs use --pretend.
"""
import argparse
import codecs
from contextlib import contextmanager
import json
import os
from pathlib import Path
import pty
import re
import runpy
import select
import statistics
import subprocess
import tempfile
import termios
import time

import pyte

HERE = Path(__file__).resolve().parent
LAB = runpy.run_path(str(HERE / "check-parallel-resume.py"))
SIZE = 128
TARGET = "app-misc/viewer"
PACKAGES = [f"app-misc/leaf{i:03}" for i in range(SIZE)]


def prepare(root, run, conflicts):
    LAB["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    write = LAB["write"]
    for i, cp in enumerate(PACKAGES):
        record = root / "var/db/pkg" / (cp + "-1")
        for key, value in {"repository": "gentoo", "SLOT": "0", "EAPI": "8", "CONTENTS": "dir /usr/bin"}.items():
            write(record / key, value + "\n")
        # Eight chains with a shared dependency at each level.
        deps = "" if i < 8 else " ".join(dict.fromkeys([PACKAGES[i-8], PACKAGES[i//8*8-8]]))
        write(repo / cp / (Path(cp).name + "-2.ebuild"), LAB["EBUILD"] + f'RDEPEND="{deps}"\n')
    required = " ".join(">=" + cp + "-2" for cp in PACKAGES[:SIZE//2])
    optional = " ".join(">=" + cp + "-2" for cp in PACKAGES[SIZE//2:])
    write(repo / TARGET / "viewer-1.ebuild", LAB["EBUILD"] +
          f'IUSE="extra"\nRDEPEND="{required} extra? ( {optional} )"\n')
    if conflicts:
        write(repo / "app-misc/decoder/decoder-1.ebuild", LAB["EBUILD"] + 'IUSE="fast"\n')
        write(repo / "app-misc/player/player-1.ebuild", LAB["EBUILD"] +
              'IUSE="+video"\nRDEPEND="video? ( app-misc/decoder[fast] )"\n')
    write(root / "var/lib/portage/world", "\n".join(PACKAGES) + "\n")
    run(["/arise", "index"], 0)


@contextmanager
def terminal(root, binary, width, *args, height=30):
    cmd = LAB["isolated_command"](root, binary) + [
        "--unsetenv", "NOCOLOR", "--setenv", "TERM", "xterm-256color", "/arise", "--pretend", *args]
    screen = pyte.Screen(width, height)
    stream = pyte.Stream(screen)
    decoder = codecs.getincrementaldecoder("utf8")()
    master, slave = pty.openpty()
    termios.tcsetwinsize(slave, (height, width))
    with os.fdopen(master, "r+b", buffering=0) as tty, os.fdopen(slave, "r+b", buffering=0) as child:
        start = time.perf_counter()
        with subprocess.Popen(cmd, stdin=child, stdout=child, stderr=child) as proc:
            child.close()

            def step(keys, expected=None, *, after=None):
                before = time.perf_counter() if keys else start
                if keys:
                    tty.write(keys)
                if expected is None and keys != b"D":
                    return
                output = bytearray()
                while (delay := before + 15 - time.perf_counter()) > 0 and select.select([tty], [], [], delay)[0]:
                    chunk = tty.read(65536)
                    end = time.perf_counter()
                    if not chunk:
                        break
                    output.extend(chunk)
                    if keys == b"D":
                        if output.endswith(b"}\r\n") or output.endswith(b"}\n"):
                            return output[output.index(b"digraph plan {"):].decode().replace("\r", "")
                        continue
                    stream.feed(decoder.decode(chunk))
                    text = "\n".join(screen.display)
                    if after is not None and after in text:
                        after = None
                    if after is None and re.search(expected, text):
                        return round(1000 * (end - before), 2)
                raise RuntimeError(f"waiting for {expected!r} {output[-200:]!r}\n" + "\n".join(screen.display))

            try:
                yield step, screen
                if proc.wait(timeout=5):
                    raise RuntimeError("Dashboard exited unsuccessfully")
            finally:
                if proc.poll() is None:
                    proc.kill()


def benchmark(root, cli, tui, runs, conflicts=False):
    run = LAB["isolated_runner"](root, cli)
    prepare(root, run, conflicts)
    reference = json.loads(run(["/arise", "--json", "--pretend", "--newuse", "--complete-graph",
                                "install", *PACKAGES], 0))
    actions = [a["cpv"] for a in reference["actions"]]
    assert reference["resolution"]["verified"] and len(actions) == SIZE and not reference.get("uninstall")
    flags = ["explore", TARGET, "--use", "extra"]
    edited = json.loads(run(["/arise", "--json", *flags], 0))
    for plan, count in [("baseline", SIZE//2 + 1), ("preview", SIZE + 1)]:
        assert edited[plan]["verified"] and edited[plan]["builds"] == count
    graph = run(["/arise", *flags, "--graph", "dot"], 0)
    with terminal(root, tui, 42, "explore", TARGET, height=13) as (step, screen):
        step(b"", r"Preview\s+65 builds")
        step(b" ", r"Preview\s+129 builds")
        assert step(b"D") == graph, "dashboard and CLI build graphs differ"
    samples = {k: [] for k in ("home", "health", "explore", "enable", "reset", "queue", "refresh")}
    if conflicts:
        report = json.loads(run(["/arise", "--json", "explore", "app-misc/player", "--fixes"], 0))
        assert [f["builds"] for f in report["fixes"]] == [2, 1]
        samples.update(blocked=[], fixes=[], trial=[])
    for _ in range(runs):
        if conflicts:
            with terminal(root, tui, 120, "explore", "app-misc/player") as (step, screen):
                samples["blocked"].append(step(b"", "compare USE fixes"))
                samples["fixes"].append(step(b"f", r"Option 1/2\s+2 builds\s+0 removals"))
                step(b"j", r"Option 2/2\s+1 build\s+0 removals")
                samples["trial"].append(step(b"\r", r"package\.use  app-misc/player:0 -video"))
                assert re.search(r"Preview\s+1\s", "\n".join(screen.display))
                step(b"u", "compare USE fixes")
                step(b"q")
        with terminal(root, tui, 120, "tui") as (step, screen):
            samples["home"].append(step(b"", "s Sort"))
            # Rendering the menu and finishing doctor health are separate milestones.
            # Both times start at process launch, including sandbox setup.
            if "128 installed records" in "\n".join(screen.display):
                samples["health"].append(samples["home"][-1])
            else:
                samples["health"].append(step(b"", "128 installed records"))
            step(b"q")
        with terminal(root, tui, 120, "explore", TARGET) as (step, screen):
            samples["explore"].append(step(b"", r"Preview\s+65\s"))
            for i in range(5):
                samples["enable"].append(step(b" ", r"Preview\s+129\s"))
                if i != 4:
                    samples["reset"].append(step(b" ", r"Preview\s+65\s"))
            assert step(b"D") == graph, "dashboard and CLI build graphs differ"
        with terminal(root, tui, 120, "search", "--tui", "leaf") as (step, screen):
            step(b"", "app-misc/leaf000")
            samples["queue"].append(step(b"+j"*(SIZE-1) + b"+P", r"Review install"))
            assert "128 builds" in screen.display[1]
            # Wait for the intermediate frame so a prior plan cannot stop the timer.
            samples["refresh"].append(step(b"r", "Review install", after="Resolving staged requests"))
            # Read package versions from the action column in display order.
            seen = {}
            while True:
                for line in screen.display:
                    match = re.search(r"app-misc/leaf\d+-2\b", line[:48])
                    if match:
                        seen[match[0]] = True
                position = re.search(r"(\d+) / (\d+)", screen.display[2])
                assert position, screen.display[2]
                current, total = map(int, position.groups())
                if current == total:
                    break
                step(b"J", rf"(?<!\d)(?!{current} / )\d+ / {total}")
            assert list(seen) == actions, (list(seen), actions)
            step(b"q", "Discard pending")
            step(b"y")
    return {key: {"median_ms": round(statistics.median(values), 2), "samples_ms": values} for key, values in samples.items()}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--conflicts", action="store_true", help="also time two verified USE alternatives")
    parser.add_argument("--runs", type=int, default=5)
    parser.add_argument("--cli", type=Path, default=Path("arise"))
    parser.add_argument("--tui", type=Path, default=Path("arise-tui"))
    args = parser.parse_args()
    if not __debug__:
        parser.error("plan verification requires Python assertions")
    if args.runs < 1:
        parser.error("--runs must be positive")
    with tempfile.TemporaryDirectory() as tmp:
        print(json.dumps(benchmark(Path(tmp), args.cli.resolve(), args.tui.resolve(), args.runs, args.conflicts), indent=2))
