"""Compare source phase entry without running earlier source phases."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from compare_phase_environment import MODULE, prepare, write


def observation(code, log, work, phase):
	text = re.sub(r"\x1b\[[0-9;]*m", "", log)
	source = work / "state-probe-1"
	markers = re.findall(r"^PMS_CWD (.*)$", text, re.M)
	error = f"failed ({phase} phase):" in text
	# pebuild may report a phase error but exit zero. Require the exact
	# directory diagnostic and reject any evidence of phase body entry.
	if error and not markers and f"source directory '{source}' doesn't exist" in text:
		return dict(exit=code, result="reject")
	if code == 0 and "ERROR:" not in text and len(markers) == 1:
		for label, path in (("WORKDIR", work), ("S", source)):
			if markers == [str(path)]:
				return dict(exit=code, result=label)
	raise ValueError(f"unclassified {phase} exit {code}, markers {markers}\n{text[-1400:]}")


def probe(root, tc, tool, local_group):
	phase = tc["phase"].removeprefix("src_")
	cmd, env = prepare(root, dict(tc, profile_eapi=tc["eapi"], defaults=""),
		tool, local_group, features="noauto test")
	work = root / "tmp/portage/app-misc/state-probe-1/work"
	if tc["archive"]:
		if tc["archive"] != "probe.tar":
			raise ValueError(tc["archive"])
		write(root / "distfiles/probe.tar", "local fixture")
	if tool == "pebuild":
		# Its standalone test command requires a previously saved shell.
		setup = subprocess.run([*cmd, "setup"], cwd=root, env=env, text=True,
			stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
		if setup.returncode or "ERROR:" in setup.stdout or not (work.parent / "temp/environment").is_file():
			raise ValueError(f"pebuild setup failed: {setup.stdout[-1000:]}")
		cmd.insert(-1, "--no-auto")
	write(work / "Makefile", tc["makefile"])
	source = work / "state-probe-1"
	if tc["source"] == "directory":
		write(source / "Makefile", tc["makefile"])
	elif tc["source"] == "file":
		write(source, "regular file")
	elif tc["source"] != "missing" or source.exists():
		raise ValueError("unexpected source fixture")
	run = subprocess.run([*cmd, phase], cwd=root, env=env, text=True,
		stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
	return observation(run.returncode, run.stdout, work, phase)


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use the caller's GID in the isolated pkgcore process")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run as an unprivileged user")
	import pkgcore
	import portage

	version = subprocess.check_output(["go", "list", "-m", "-f", "{{.Version}}", MODULE], text=True).strip()
	fixtures = subprocess.check_output(["go", "run", MODULE + "/cmd/pmscwd"], text=True)
	events = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/phaseproto",
		"-run", "^TestPMSWorkingDirectory$"], text=True)
	passed = {e["Test"] for e in map(json.loads, events.splitlines()) if e["Action"] == "pass" and "Test" in e}
	rows = []
	for tc in map(json.loads, fixtures.splitlines()):
		key = tc["eapi"] + "/" + tc["name"]
		if "TestPMSWorkingDirectory/" + key not in passed:
			raise ValueError(f"missing Arise evidence for {key}")
		row = dict(eapi=tc["eapi"], name=tc["name"], phase=tc["phase"], arise=tc["want"])
		for tool in ("ebuild", "pebuild"):
			with tempfile.TemporaryDirectory() as directory:
				try:
					row[tool] = probe(Path(directory), tc, tool, args.local_group)
				except ValueError as err:
					raise ValueError(f"{key} {tool}: {err}") from err
		rows.append(row)
	if len(rows) != 39 or len({(r["eapi"], r["name"]) for r in rows}) != 39:
		raise ValueError("incomplete working directory comparison")
	print(json.dumps(dict(gentooling=version, portage=portage.VERSION, pkgcore=pkgcore.__version__,
		local_group=args.local_group, rows=rows), indent=2))


if __name__ == "__main__":
	main()
