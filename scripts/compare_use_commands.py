"""Replay the USE disagreement matrix in disposable emerge and pmerge roots."""
import json
from pathlib import Path
import re
import subprocess
import tempfile


def fixture(root, api, expr, use):
	# Only the synthetic alphabet belongs in the two shell inputs.
	if api not in ("7", "8", "9") or not re.fullmatch(r"[abcde!?|^() ]+", expr) or not re.fullmatch("[abcde ]*", use):
		raise ValueError("unexpected USE matrix input")
	files = {
		"etc/portage/repos.conf": f"[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = {root}/repo\nauto-sync = no",
		"etc/portage/make.conf": f'ACCEPT_LICENSE="*"\nUSE="{use}"\nACCEPT_KEYWORDS="amd64"',
		"repo/metadata/layout.conf": "masters =\nuse-manifests = false",
		"repo/profiles/repo_name": "gentoo",
		"repo/profiles/arch.list": "amd64",
		"repo/profiles/categories": "cat",
		"repo/profiles/default/eapi": "7",
		"repo/profiles/default/make.defaults": 'ARCH="amd64"\nCHOST="x86_64-pc-linux-gnu"',
		"repo/profiles/default/packages": "",
		"repo/licenses/MIT": "fixture",
		"repo/cat/probe/probe-1.ebuild": (
			f'EAPI={api}\nDESCRIPTION="probe"\nSLOT=0\nKEYWORDS=amd64\nLICENSE=MIT\n'
			f'IUSE="a b c d e"\nREQUIRED_USE="{expr}"'
		),
	}
	for name, text in files.items():
		path = root / name
		path.parent.mkdir(parents=True, exist_ok=True)
		path.write_text(text + "\n")
	(root / "etc/portage/make.profile").symlink_to(root / "repo/profiles/default")


def decision(status, output):
	if status == 0 and "cat/probe-1::gentoo" in output and "1 package" in output:
		return True
	failure = "failed REQUIRED_USE" in output or "REQUIRED_USE flag constraints are unsatisfied" in output
	if status == 1 and "cat/probe-1" in output and failure:
		return False
	raise ValueError(f"unexpected command result {status}\n{output}")


def check(api, expr, use, portage, pkgcore):
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		fixture(root, api, expr, use)
		env = dict(PATH="/usr/bin:/bin", PORTAGE_CONFIGROOT=directory, ROOT=directory,
			PORTAGE_TMPDIR=directory, HOME=directory, LANG="C", PYTHONDONTWRITEBYTECODE="1")
		for command, want in (
			(["emerge", "--color=n", "--autounmask=n"], portage),
			(["pmerge", "--config", str(root / "etc/portage"), "--color=false"], pkgcore),
		):
			run = subprocess.run(command + ["--pretend", "--nodeps", "--verbose", "cat/probe"],
				cwd=root, env=env, text=True, capture_output=True, timeout=30)
			print(json.dumps(dict(api=api, expr=expr, use=use, command=command[0],
				status=run.returncode, stdout=run.stdout, stderr=run.stderr)), flush=True)
			if decision(run.returncode, run.stdout + run.stderr) != want:
				raise ValueError(f"{command[0]} disagrees with its library for {api} {expr} USE={use!r}")


def main():
	snapshot = Path(__file__).resolve().parents[1] / "docs/compatibility/differences.json"
	rows = [r for r in json.loads(snapshot.read_text())["rows"] if r["kind"] == "use"]
	if not rows:
		raise ValueError("missing USE examples")
	for api in ("7", "8", "9"):
		for row in rows:
			if api in row["counts"]:
				check(api, row["expression"], row["example"], row["portage"], row["pkgcore"])
		for op in ("||", "^^", "??"):
			check(api, op + " ( a? ( b ) c )", "c", True, True)
			if op != "??":
				check(api, op + " ( a? ( b ) c )", "", False, False)


if __name__ == "__main__":
	main()
