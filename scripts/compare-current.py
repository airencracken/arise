#!/usr/bin/env python3
"""Compare live estimates on controlled histories. No real merge or host log needed."""
import argparse
import os
from pathlib import Path
import subprocess
import tempfile
import time


def compare(directory, binary):
    target = "llvm-core/clang-23.1.6-r1"
    log = directory / "emerge.log"
    # Genlop discovers sandbox processes through ps. Supply one fixture
    # entry just for that process. Arise sees our open writable build log.
    ps = directory / "ps"
    ps.write_text("#!/bin/sh\nprintf '%s\\n' 'PID COMMAND' '123 [" + target + "] sandbox build'\n")
    ps.chmod(0o700)
    env = dict(os.environ, PATH=str(directory) + ":" + os.environ["PATH"])
    for name, samples in (
            ("uniform", [3000] * 10),
            ("one slow merge", [3000] * 9 + [18000]),
            ("short and slow merges", [3000] * 8 + [1200, 18000]),
            ("variable", [800, 1200, 2000, 3600, 4500])):
        print(name, samples, flush=True)
        now = int(time.time())
        with log.open("w") as f:
            for i, seconds in enumerate(samples):
                start = now - 86400 * (len(samples) - i)
                subject = f"(1 of 1) {target}::gentoo to /"
                print(f"{start}:  >>> emerge {subject}", file=f)
                print(f"{start + seconds}:  ::: completed emerge {subject}", file=f)
            print(f"{now - 600}:  >>> emerge (143 of 226) {target}::gentoo to /", file=f)
        with (directory / "llvm-core:clang-23.1.6-r1:20261218-184220.log").open("w"):
            subprocess.run([binary, "history", "current", "--log", log], check=True, timeout=30)
            subprocess.run(["genlop", "-cn", "-f", log], env=env, check=True, timeout=30)
            subprocess.run(["qlop", "-CtrH", "-f", log], check=True, timeout=30)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="arise-eta-") as temp:
        compare(Path(temp), args.binary.resolve(strict=True))
