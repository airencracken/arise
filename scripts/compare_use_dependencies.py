"""Compare the portable PMS USE dependency cases with two atom matchers."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile
from types import SimpleNamespace


CORPUS = Path(__file__).resolve().parents[1] / "docs/compatibility/pms-use-deps.jsonl"


class Provider(str):
	"""Portage's match_from_list takes CPVs with an iuse and use interface."""
	cp = "cat/pkg"


def observe(case):
	from portage.dep import Atom, match_from_list
	from pkgcore.ebuild.atom import atom
	from pkgcore.test.misc import FakePkg

	caller = frozenset(["x"] if case["caller"] else [])
	declared = frozenset(["x"] if case["provider"] != "absent" else [])
	enabled = frozenset(["x"] if case["provider"] == "on" else [])

	def valid(flags):
		return flags in declared if isinstance(flags, str) else declared.issuperset(flags)

	candidate = Provider("cat/pkg-1")
	candidate.iuse = SimpleNamespace(is_valid_flag=valid)
	candidate.use = SimpleNamespace(enabled=enabled)
	api, dep = case["eapi"], case["atom"]
	requirement = Atom(dep, eapi=api).evaluate_conditionals(caller)
	portage = bool(match_from_list(requirement, [candidate]))

	pkg = FakePkg(str(candidate), eapi=api, iuse=declared, use=enabled)
	terms = []
	atom(dep, eapi=api).evaluate_conditionals(None, terms, caller)
	requirement, = terms
	return dict(portage=portage, pkgcore=bool(requirement.match(pkg)))


def decision(tool, status, output):
	if status == 0 and all(token in output for token in ("cat/probe-1::gentoo", "cat/pkg-1::gentoo", "2 packages")):
		return True
	if status == 1 and "cat/probe-1" in output:
		if tool == "emerge" and "Missing IUSE: x" in output and "cat/pkg-1" in output:
			return False
		if tool == "pmerge" and "resolution failed" in output and "request cat/pkg[" in output:
			return False
	raise ValueError(f"unexpected {tool} result {status}\n{output}")


def commands(case):
	from compare_use_commands import fixture
	api, dep = case["eapi"], case["atom"]
	if not re.fullmatch(r"cat/pkg\[[x!=?(),+-]+\]", dep) or case["provider"] != "absent":
		raise ValueError("unexpected input for missing IUSE check")
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		fixture(root, api, "a", "")
		header = f'EAPI={api}\nDESCRIPTION="probe"\nSLOT=0\nKEYWORDS=amd64\nLICENSE=MIT\n'
		flag = "+x" if case["caller"] else "-x"
		(root / "repo/cat/probe/probe-1.ebuild").write_text(header + f'IUSE="{flag}"\nRDEPEND="{dep}"\n')
		provider = root / "repo/cat/pkg/pkg-1.ebuild"
		provider.parent.mkdir()
		provider.write_text(header + 'IUSE=""\n')
		env = dict(PATH="/usr/bin:/bin", PORTAGE_CONFIGROOT=directory, ROOT=directory,
			PORTAGE_TMPDIR=directory, HOME=directory, LANG="C", PYTHONDONTWRITEBYTECODE="1")
		results = {}
		for command in (["emerge", "--color=n", "--autounmask=n"],
				["pmerge", "--config", str(root / "etc/portage"), "--color=false"]):
			run = subprocess.run(command + ["--pretend", "--verbose", "cat/probe"], cwd=root,
				env=env, text=True, capture_output=True, timeout=60)
			results[command[0]] = decision(command[0], run.returncode, run.stdout + run.stderr)
		return results


def replay(row):
	return row["provider"] == "absent" and (row["portage"] != row["pkgcore"] or
		not row["caller"] and row["atom"] in ("cat/pkg[x]", "cat/pkg[x(-)=]"))


def main():
	import portage
	import pkgcore
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--commands", action="store_true", help="also check differences and controls in disposable roots")
	args = parser.parse_args()
	raw = CORPUS.read_bytes()
	rows = []
	for line in raw.splitlines():
		case = json.loads(line)
		row = case | observe(case)
		if args.commands and replay(row):
			row.update(commands(case))
		rows.append(row)
	print(json.dumps(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__,
		corpus_sha256=hashlib.sha256(raw).hexdigest(), rows=rows), indent=2, sort_keys=True))


if __name__ == "__main__":
	main()
