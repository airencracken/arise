"""Compare direct set membership and search results with local Portage."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile

import portage
from portage._sets import load_default_config


def compare(command, name, atoms, db, installed=False):
    if installed:
        source = "installed"
        options = ["--installed"]
        expected = {str(cpv) for atom in atoms for cpv in db.match(atom)}
    else:
        source = "repository"
        options = ["--repo-only", "--versions"]
        expected = {str(cpv) for atom in atoms for cpv in db.xmatch("match-all", atom)}
    raw = subprocess.check_output([
        *command, "search", "--" + name, "--json", *options,
    ], timeout=120)
    versions = []
    for row in json.loads(raw):
        prefix = f"{row['Category']}/{row['Package']}-"
        if installed:
            versions.extend(prefix + item["Version"] for item in row["InstalledVersions"])
        else:
            versions.extend(prefix + version for version in row["AllVersions"])
    actual = set(versions)
    if not expected or actual != expected or len(actual) != len(versions):
        raise SystemExit(
            f"@{name} {source} expected {len(expected)}, got {len(versions)} "
            f"({len(actual)} unique), missing {sorted(expected - actual)[:10]}, "
            f"extra {sorted(actual - expected)[:10]}"
        )
    print(f"@{name} matched Portage for {len(atoms)} atoms and {len(actual)} {source} versions")


def changed_dependencies(db):
    # Portage 3.0.83 strip_slots mutates its input and returns None.
    # Compare the reduced trees themselves, independently of ChangedDepsSet.
    from portage.dep import Atom, use_reduce
    from portage.dep._slot_operator import strip_slots
    from portage.exception import PortageKeyError

    def dependencies(values, flags):
        result = []
        for raw in values[:-1]:
            tree = use_reduce(raw, uselist=flags, eapi=values[-1], token_class=Atom)
            strip_slots(tree)
            result.append(tree)
        return result

    keys = ["RDEPEND", "IDEPEND", "PDEPEND", "EAPI"]
    installed, source = db["vartree"].dbapi, db["porttree"].dbapi
    for cpv in installed.cpv_all():
        try:
            recipe = source.aux_get(cpv, keys)
        except PortageKeyError:
            continue
        built = installed.aux_get(cpv, keys + ["USE"])
        flags = frozenset(built[-1].split())
        if dependencies(recipe, flags) != dependencies(built[:-1], flags):
            yield "=" + str(cpv)


def compare_members(command, sets, db):
    catalog = json.loads(subprocess.check_output([*command, "--json", "sets"], timeout=120))
    entries = {row["name"][1:]: row["data"] for row in catalog["items"]}
    for name in ("world", "system", "selected", "installed", "live-rebuild",
                 "module-rebuild", "x11-module-rebuild", "golang-rebuild",
                 "rust-rebuild", "changed-subslot", "unavailable", "downgrade", "changed-deps"):
        data = entries[name]
        if "error" in data:
            raise SystemExit(data["error"])
        actual = set(data["members"])
        expected = set(map(str, sets.getSetAtoms(name)))
        if name == "changed-deps":
            normalized = set(changed_dependencies(db))
            print(f"@{name} Portage reports {len(expected)}, reduced dependency lists give {len(normalized)}")
            expected = normalized
        if actual != expected or len(actual) != len(data["members"]):
            raise SystemExit(f"@{name} missing {sorted(expected-actual)[:10]}, extra {sorted(actual-expected)[:10]}")
        print(f"@{name} verified {len(actual)} direct targets")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arise", type=Path)
    args = parser.parse_args()
    db = portage.db[portage.root]
    sets = load_default_config(portage.settings, db)
    root = Path(portage.settings["EROOT"])
    config = Path(portage.settings["PORTAGE_CONFIGROOT"]) / "etc/portage"
    with tempfile.TemporaryDirectory(prefix="arise-sets-") as scratch:
        command = [
            args.arise.resolve(), "--db", Path(scratch) / "db",
            "--portage-config-root", config,
            "--world-file", root / "var/lib/portage/world",
            "--vdb-dir", root / "var/db/pkg",
            "--repo", portage.settings["PORTDIR"],
        ]
        subprocess.run([*command, "index"], check=True, timeout=300)
        compare_members(command, sets, db)
        for name in ("system", "world"):
            atoms = sets.getSetAtoms(name)
            compare(command, name, atoms, db["porttree"].dbapi)
            compare(command, name, atoms, db["vartree"].dbapi, installed=True)


if __name__ == "__main__":
    main()
