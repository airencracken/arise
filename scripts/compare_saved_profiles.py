"""Compare profile controls in the staged image and saved declarations."""
import argparse
import bz2
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from compare_phase_environment import MODULE, probe


def inspect_image(payload):
	match = re.fullmatch(r"install (build|missing) (exported|shell) original\n", payload)
	if not match or match.groups() == ("missing", "exported"):
		raise ValueError(f"unexpected profile or failed ordinary variable control: {payload!r}")
	return match[2] if match[1] == "build" else "missing"


def declaration(text):
	"""Check literal declarations, without evaluating a foreign shell."""
	names = re.findall(r"^(?:declare -[-a-zA-Z]+ |export )?(PROBE_ORDINARY|USE_EXPAND)=", text, re.M)
	if names.count("PROBE_ORDINARY") != 1 or names.count("USE_EXPAND") > 1:
		raise ValueError("missing or duplicate saved declaration")
	return "USE_EXPAND" in names


def collect(tc, tool, local_group):
	api = tc["eapi"]
	case = dict(profile_eapi=api, defaults=tc["build_defaults"], ebuild=tc["ebuild"])
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		code, log = probe(root, case, tool, local_group, package="probe")
		build = root / "tmp/portage/app-misc/probe-1"
		if code or "ERROR:" in log:
			raise ValueError(f"{tool} EAPI {api} failed to stage probe-1\n{log[-1000:]}")
		payload = (build / "image/usr/share/probe/profile").read_text()
		result = dict(install=inspect_image(payload), saved=declaration((build / "temp/environment").read_text()))
		if tool == "ebuild":
			result["build_info"] = declaration(bz2.decompress((build / "build-info/environment.bz2").read_bytes()).decode())
		return result


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use the caller's GID for the isolated pkgcore builds")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run as an unprivileged user")
	import pkgcore
	import portage

	raw = subprocess.check_output(["go", "run", MODULE + "/cmd/pmssavedprofile"])
	fixtures = list(map(json.loads, raw.splitlines()))
	if [tc["eapi"] for tc in fixtures] != ["7", "8", "9"]:
		raise ValueError("expected one fixture per EAPI")
	log = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/rebuild",
		"-run", "^TestPMSSavedProfile$"], text=True)
	passed = {e.get("Test") for e in map(json.loads, log.splitlines()) if e["Action"] == "pass"}
	rows = []
	for tc in fixtures:
		api = tc["eapi"]
		for mode in ("source", "binary"):
			if f"TestPMSSavedProfile/{api}/{mode}" not in passed:
				raise ValueError(f"missing Arise result for {api}/{mode}")
		rows.append(dict(eapi=api, arise=inspect_image(tc["initial"]),
			portage=collect(tc, "ebuild", args.local_group), pkgcore=collect(tc, "pebuild", args.local_group)))
	print(json.dumps(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__, local_group=args.local_group,
		sha256=hashlib.sha256(raw).hexdigest(), rows=rows), indent=2))


if __name__ == "__main__":
	main()
