"""Replay the pinned installed-state corpus across a package manager boundary."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile

from compare_phase_environment import MODULE, probe


def collect(out, fixture, tool, local_group):
	api = fixture["eapi"]
	case = dict(profile_eapi=api, defaults="", ebuild=fixture["app-misc/probe/probe-1.ebuild"],
		eclasses={"savedstate": fixture["eclass/savedstate.eclass"]})
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		code, log = probe(root, case, tool, local_group, package="probe")
		build = root / "tmp/portage/app-misc/probe-1"
		payload = build / "image/usr/share/payload"
		if code or not payload.is_file() or payload.read_bytes() != b"1\n":
			raise ValueError(f"{tool} EAPI {api} failed to stage probe-1 (exit {code})\n{log[-1500:]}")
		(out / f"{api}-{tool}.saved").write_bytes((build / "temp/environment").read_bytes())
		if tool == "ebuild":
			(out / f"{api}-build-info.bz2").write_bytes((build / "build-info/environment.bz2").read_bytes())


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use the caller's GID for temporary pkgcore build directories")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run the comparison as an unprivileged user")
	import pkgcore
	import portage

	data = subprocess.check_output(["go", "run", MODULE + "/cmd/pmsstate"], text=True)
	fixtures = list(map(json.loads, data.splitlines()))
	if [row["eapi"] for row in fixtures] != ["7", "8", "9"]:
		raise ValueError("expected one fixture per supported EAPI")
	with tempfile.TemporaryDirectory() as directory:
		out = Path(directory)
		for fixture in fixtures:
			for tool in ("ebuild", "pebuild"):
				collect(out, fixture, tool, args.local_group)
		# The producer roots are gone. Only the three shells per EAPI remain.
		test = subprocess.run(["go", "test", "-tags=live_portage", "-count=1", "-json",
			"-run", "^TestExternalState$", "./internal/rebuild"],
			env=dict(os.environ, ARISE_TEST_SAVED_SHELLS=directory), text=True, stdout=subprocess.PIPE)
		if test.returncode:
			raise RuntimeError(test.stdout[-4000:])
		passed = {e.get("Test") for e in map(json.loads, test.stdout.splitlines()) if e["Action"] == "pass"}
		cases = [f"TestExternalState/{api}/{name}{suffix}" for api in "789"
			for name in ("ebuild.saved", "pebuild.saved", "build-info.bz2") for suffix in ("", "/move")]
		if set(cases) - passed:
			raise ValueError(f"missing replay results: {sorted(set(cases) - passed)}")
	print(json.dumps(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__,
		local_group=args.local_group, passed=cases), indent=2))


if __name__ == "__main__":
	main()
