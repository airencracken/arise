"""Compare indexed and installed @system and @world version with Portage."""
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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("arise", type=Path)
    args = parser.parse_args()
    db = portage.db[portage.root]
    sets = load_default_config(portage.settings, db)
    root = Path(portage.settings["EROOT"])
    with tempfile.TemporaryDirectory(prefix="arise-sets-") as scratch:
        command = [
            args.arise.resolve(), "--db", Path(scratch) / "db",
            "--portage-config-root", root / "etc/portage",
            "--world-file", root / "var/lib/portage/world",
            "--vdb-dir", root / "var/db/pkg",
            "--repo", portage.settings["PORTDIR"],
        ]
        subprocess.run([*command, "index"], check=True, timeout=300)
        for name in ("system", "world"):
            atoms = sets.getSetAtoms(name)
            compare(command, name, atoms, db["porttree"].dbapi)
            compare(command, name, atoms, db["vartree"].dbapi, installed=True)


if __name__ == "__main__":
    main()
