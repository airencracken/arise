"""Compare staged nonfatal and pipeline statuses without installing a package."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

from compare_phase_environment import MODULE, probe


def observation(api, data):
	# These controls distinguish an executed command from missing output,
	# truncated logs and a successful wrapper that never invoked its child.
	lines = data.splitlines()
	if not data.endswith("\n") or len(lines) < 4 or lines[:2] != ["37", "entered"] or lines[3] != "via xargs":
		raise ValueError(f"missing argument, child or xargs control: {data!r}")
	if lines[2] not in ("0", "42"):
		raise ValueError(f"unexpected external status: {lines[2]}")
	if api == "9":
		if lines[4:] != ["6 0 19 0", "19", "0 0", "0"]:
			raise ValueError(f"unexpected pipestatus: {lines[4:]}")
	elif (len(lines) != 7 or any(x not in ("missed", "caught") for x in lines[4:6])
			or lines[6] not in ("clean", "rejected")):
		raise ValueError(f"unexpected assertion results: {lines[4:]}")
	return data


def collect(tc, tool, local_group):
	api = tc["eapi"]
	case = dict(profile_eapi=api, defaults="", ebuild=tc["ebuild"])
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		code, log = probe(root, case, tool, local_group)
		image = root / "tmp/portage/app-misc/state-probe-1/image"
		if code or not (image / "usr/share/probe/status").is_file():
			raise ValueError(f"{tool} EAPI {api} failed to stage status\n{log[-1000:]}")
		return observation(api, (image / "usr/share/probe/status").read_bytes().decode())


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use caller's GID for isolated pkgcore builds")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run as an unprivileged user")
	import pkgcore
	import portage

	raw = subprocess.check_output(["go", "run", MODULE + "/cmd/pmscommandstatus"])
	fixtures = list(map(json.loads, raw.splitlines()))
	if [tc["eapi"] for tc in fixtures] != ["7", "8", "9"]:
		raise ValueError("expected one fixture per EAPI")
	log = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/phaseproto",
		"-run", "^TestPMSCommandStatus$"], text=True)
	passed = {e.get("Test") for e in map(json.loads, log.splitlines()) if e["Action"] == "pass"}
	rows = []
	for tc in fixtures:
		api = tc["eapi"]
		if f"TestPMSCommandStatus/{api}" not in passed:
			raise ValueError(f"missing Arise result for {api}")
		rows.append(dict(eapi=api, arise=observation(api, tc["want"]),
			portage=collect(tc, "ebuild", args.local_group), pkgcore=collect(tc, "pebuild", args.local_group)))
	print(json.dumps(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__, local_group=args.local_group,
		sha256=hashlib.sha256(raw).hexdigest(), rows=rows), indent=2))


if __name__ == "__main__":
	main()
