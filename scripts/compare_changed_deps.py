"""Compare dependency changes in a disposable repository and installed database."""
import argparse
import json
from pathlib import Path
import re
import tempfile

from bench_admin import Fixture, require, write


def inputs():
    lib = "app-misc/library"
    # Retire build-host requirements so alternate ROOT needs no host installs.
    return [
        ("runtime", "RDEPEND", "", lib),
        ("installer", "IDEPEND", lib, ""),
        ("post", "PDEPEND", lib, ""),
        ("tool", "BDEPEND", lib, ""),
        ("headers", "DEPEND", lib, ""),
        ("unchanged", "RDEPEND", lib, lib),
        ("binding", "RDEPEND", lib + ":0/1=", lib + ":="),
        ("disabled", "RDEPEND", "", f"video? ( {lib} )"),
    ]


def populate(f):
    f.package("app-misc/library", "1", installed=True, SLOT="0/1")
    names = []
    for name, field, old, new in inputs():
        cp = "app-misc/" + name
        names.append(cp)
        f.package(cp, "1", installed=True, IUSE="video", **{field: new})
        write(f.vdb / (cp + "-1") / field, old + "\n")
    write(f.world, "\n".join(names) + "\n")


def pkgcore_control():
    # pmerge has no corresponding option. Compare the fixture expressions
    # using pkgcore's library and an explicit binding policy in this script.
    from pkgcore.ebuild.atom import atom
    from pkgcore.ebuild.conditionals import DepSet

    def active(expr):
        deps = DepSet.parse(expr, atom).evaluate_depset(frozenset())
        # Every active dependency in this fixture is a top-level atom.
        require(all(isinstance(a, atom) for a in deps), "expected flat fixture")
        return [a.with_slot(None) if a.slot_operator == "=" else a for a in deps]

    changed = [(name, field) for name, field, old, new in inputs() if active(old) != active(new)]
    print("pkgcore library, fixture comparison only", sorted(changed))


def run(f, args):
    result = f.run(*args)
    require(result.returncode == 0, f"{args}: {result.stderr.decode()[:600]}")
    return result.stdout.decode()


def compare(f, binary, references):
    arise = [binary, "--db", f.root / "db"]
    run(f, [*arise, "index"])
    arise.append("--json")
    runtime = ["installer", "post", "runtime"]
    cases = [
        ("set", ["-p", "@changed-deps"], runtime),
        ("control", ["-puD", "@world"], []),
        ("runtime", ["-puD", "--changed-deps", "--with-bdeps=n", "@world"], runtime),
        ("build", ["-puD", "--changed-deps", "--with-bdeps=y", "@world"],
         sorted([*runtime, "headers", "tool"])),
    ]
    for name, args, expected in cases:
        if name == "set":
            data = json.loads(run(f, [*arise, "sets", "@changed-deps"]))
            targets = [cpv.removeprefix("=") for cpv in data["items"][0]["data"]["members"]]
            require(sorted(targets) == [f"app-misc/{p}-1" for p in expected], f"members: {targets}")
        data = json.loads(run(f, [*arise, *args]))
        require(data["complete"] and data["resolution"]["verified"] and not data.get("uninstall"), name)
        require(all(a["action"] == "reinstall" for a in data["actions"]), name)
        targets = [a["cpv"] for a in data["actions"]]
        require(sorted(targets) == [f"app-misc/{p}-1" for p in expected], f"{name}: {targets}")
        print("arise", name, sorted(targets))
    if not references:
        return
    for name, args, _ in cases:
        out = run(f, ["emerge", "--color=n", "--autounmask=n", "--usepkg=n", "--package-moves=n", *args])
        print("emerge", name, sorted(re.findall(r"^\[ebuild[^]]*\]\s+(\S+)", out, re.M)))
    pkgcore_control()
    pmerge = ["pmerge", "--config", f.config, "--color", "false"]
    print("pmerge sets", run(f, [*pmerge, "--list-sets"]).split())
    for args, unsupported in [(["-p", "@changed-deps"], "unknown set"),
                              (["-puD", "--changed-deps", "@world"], "unrecognized arguments")]:
        result = f.run(*pmerge, *args)
        if result.returncode == 2 and unsupported in result.stderr.decode():
            print("pmerge", args, "unsupported")
        else:
            require(result.returncode == 0, result.stderr.decode())
            print("pmerge", args, result.stdout.decode())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arise", type=Path)
    parser.add_argument("--references", action="store_true", help="also run emerge and pmerge")
    options = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        fixture = Fixture(Path(tmp))
        populate(fixture)
        compare(fixture, options.arise.resolve(), options.references)
