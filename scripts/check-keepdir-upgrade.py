#!/usr/bin/env python3
"""Reproduce an older Arise keepdir transition in a disposable live root."""
from pathlib import Path
import runpy
import sys
import tempfile

helpers = runpy.run_path(str(Path(__file__).with_name("check-parallel-resume.py")))
write = helpers["write"]
cp = "media-radio/svxlink"
dirs = ["var/lib/svxlink/pki", "var/spool/svxlink/propagation_monitor",
        "var/spool/svxlink/qso_recorder", "var/spool/svxlink/voice_mail"]
old = ".keep_media-radio_svxlink_0"
new = ".keep_media-radio_svxlink-0"


def check(root, binary, previous=None, reinstall=False):
    helpers["prepare"](root)
    repo = root / "var/db/repos/gentoo"
    write(repo / "profiles/categories", "app-misc\nmedia-radio\n")
    recipe = helpers["EBUILD"].split("src_compile()")[0] + 'src_compile() { :; }\nsrc_install() {\n'
    for v in ("1", "2"):
        commands = []
        for directory in dirs:
            commands.append(f"keepdir /{directory} || die")
            if v == "1":
                commands.append(f'mv "$D/{directory}/{new}" "$D/{directory}/{old}" || die')
        write(repo / cp / f"svxlink-{v}.ebuild", recipe + "\n".join(commands) + "\n}\n")
    run = helpers["isolated_runner"](root, previous or binary)
    run(["/arise", "index"], 0)
    run(["/arise", "install", "=" + cp + "-1"], 0)
    version = "1" if reinstall else "2"
    if reinstall:
        (repo / cp / "svxlink-2.ebuild").replace(repo / cp / "svxlink-1.ebuild")
        run(["/arise", "index"], 0)
    markers = [root / d / new for d in dirs]
    for marker in markers:
        write(marker, "")
        marker.chmod(0o644)
    inodes = [p.stat().st_ino for p in markers]
    sentinel = root / dirs[0] / "local-data"
    write(sentinel, "keep me")
    write(markers[-1], "local")
    failure = run(["/arise", "install", "=" + cp + "-" + version], 1)
    blocked = markers[0] if previous else markers[-1]
    if str(blocked.relative_to(root)) not in failure or markers[-1].read_text() != "local":
        raise RuntimeError(failure)
    if not all((root / d / old).is_file() for d in dirs):
        raise RuntimeError("Failed validation removed the old package's markers")
    write(markers[-1], "")
    run = helpers["isolated_runner"](root, binary)
    run(["/arise", "--resume"], 0)
    contents = (root / "var/db/pkg" / (cp + "-" + version) / "CONTENTS").read_text()
    for d in dirs:
        if (root / d / old).exists() or f"obj /{d}/{new} " not in contents:
            raise RuntimeError(contents)
    if [p.stat().st_ino for p in markers] != inodes or sentinel.read_text() != "keep me":
        raise RuntimeError("Upgrade replaced a reused marker or changed local state")
    print(f"Verified collision, resume, and in-place adoption of all four markers from version 1 to {version}")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="arise-keepdir-") as temp:
        previous = Path(sys.argv[2]).resolve(strict=True) if len(sys.argv) > 2 else None
        binary = Path(sys.argv[1]).resolve(strict=True)
        check(Path(temp) / "upgrade", binary, previous)
        check(Path(temp) / "reinstall", binary, previous, reinstall=True)
