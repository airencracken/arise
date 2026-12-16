"""Compare the three solvers' pretend plans for Gentooling's RDEPEND blockers."""
import argparse
import json
from pathlib import Path
import re
import subprocess
import tempfile

from compare_phase_order import prepare, run


def populate(root, case):
	env = prepare(root)
	repo = Path(env["PORTDIR"])
	(repo / "profiles/categories").write_text("app-misc\ncat\n")
	recipes = [("app", "1:0"), ("lib", "1:0")]
	recipes.extend(("lib", spec) for spec in case.get("library_versions", ()))
	for name, spec in recipes:
		version, slot = spec.split(":")
		meta = dict(EAPI=case["eapi"], SLOT=slot, KEYWORDS="amd64", LICENSE="MIT", DESCRIPTION="probe")
		if name == "app":
			meta["RDEPEND"] = case["expression"]
		ebuild = repo / f"cat/{name}/{name}-{version}.ebuild"
		ebuild.parent.mkdir(exist_ok=True, parents=True)
		ebuild.write_text("".join(f'{key}="{value}"\n' for key, value in meta.items()))
		if name == "lib" and version == "1":
			rec = root / "var/db/pkg/cat/lib-1"
			rec.mkdir(parents=True)
			installed = dict(meta, repository="gentoo", COUNTER="1", CONTENTS="", IUSE="", USE="",
				RDEPEND="", DEPEND="", BDEPEND="", PDEPEND="", BUILD_TIME="1", CATEGORY="cat", PF="lib-1")
			for key, value in installed.items():
				(rec / key).write_text(value + "\n" if value else "")
			(rec / ebuild.name).write_text(ebuild.read_text())
	return env


def decision(tool, status, output):
	# A bad profile or a command failure is never evidence of a blocker.
	signals = {
		"arise": r"cat/app remains blocked by cat/app",
		"portage": r"\[blocks B\s*\]\s+cat/app\b",
		"pkgcore": r"failed due to (?:rdepend blocker: !|failed inserting: \[<atom !)",
	}
	if status == 1 and re.search(signals[tool], output):
		return "reject"
	actions = sorted(re.findall(r"^\s*\[(ebuild|uninstall)[^\]]*\]\s+([^:\s]+)", output, re.M))
	plans = {
		(("ebuild", "cat/app-1"),): "keep",
		(("ebuild", "cat/app-1"), ("ebuild", "cat/lib-2")): "upgrade",
		(("ebuild", "cat/app-1"), ("uninstall", "cat/lib-1")): "remove",
	}
	if status or tuple(actions) not in plans:
		raise ValueError(f"unexpected {tool} plan (exit {status})\n{output}")
	return plans[tuple(actions)]


def compare(binary, case):
	with tempfile.TemporaryDirectory(prefix="arise-block-") as tmp:
		root = Path(tmp)
		env = populate(root, case)
		commands = {
			"arise": [binary, "--db", root / "db", "--vdb-dir", root / "var/db/pkg"],
			"portage": ["emerge", "--color=n", "--autounmask=n", "--usepkg=n", "--package-moves=n"],
			"pkgcore": ["pmerge", "--config", root / "etc/portage", "--color", "false"],
		}
		run([*commands["arise"], "index"], env)
		row = dict(eapi=case["eapi"], name=case["name"], expression=case["expression"])
		for tool, cmd in commands.items():
			proc = subprocess.run([*cmd, "-p", "-u", "-D", "cat/app"], env=env, text=True,
				stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
			row[tool] = decision(tool, proc.returncode, proc.stdout)
		return row


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("arise", type=Path)
	args = parser.parse_args()
	corpus = subprocess.check_output(["go", "run", "github.com/airencracken/gentooling/cmd/pmsblock"], text=True)
	for line in corpus.splitlines():
		case = json.loads(line)
		# Build hosts can differ between tools. Compare only the target ROOT.
		if case["field"] == "RDEPEND":
			print(json.dumps(compare(args.arise.resolve(), case)), flush=True)


if __name__ == "__main__":
	main()
