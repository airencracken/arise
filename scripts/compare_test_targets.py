"""Compare default src_test target selection in disposable Gentoo roots."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from compare_phase_environment import prepare

EAPIS = ("7", "8", "9")
FALLBACK = "test:\n\t@echo PMS_TEST\n"
# The Arise regression exercises the implicit default and verifies the
# actual file written. The external runners bracket default with markers.
CASES = {
	"check": ("check:\n\t@echo PMS_CHECK\n" + FALLBACK, "check"),
	"fallback": (FALLBACK, "test"),
	"recursive-check": ("check:\n\t$(MAKE) -f /dev/null check\n" + FALLBACK, "abort"),
	"recursive-test": ("test:\n\t$(MAKE) -f /dev/null test\n", "abort"),
}


def recipe(api, makefile):
	return f"EAPI={api}\n" + '''DESCRIPTION="Recursive test targets"
HOMEPAGE="https://example.org/"
LICENSE="MIT"
KEYWORDS="amd64"
SLOT=0
S=$WORKDIR
src_unpack() {
	cat > Makefile <<'MAKEFILE' || die
''' + makefile + '''MAKEFILE
}
src_compile() { :; }
src_test() {
	echo PMS_ENTER
	default
	echo PMS_RETURN
}
'''


def observation(code, log):
	text = re.sub(r"\x1b\[[0-9;]*m", "", log)
	markers = [line for line in text.splitlines() if line.startswith("PMS_")]
	if code == 0 and "ERROR:" not in text and "failed (test phase)" not in text:
		for outcome, middle in (("check", ["PMS_CHECK"]), ("test", ["PMS_TEST"]), ("skip", [])):
			if markers == ["PMS_ENTER", *middle, "PMS_RETURN"]:
				return outcome
	if (markers == ["PMS_ENTER"] and "failed (test phase)" in text
			and "No rule to make target" in text):
		return "abort"
	raise ValueError(f"unclassified test exit {code}, markers {markers}\n{text[-1000:]}")


def probe(api, makefile, tool, local_group):
	with tempfile.TemporaryDirectory() as directory:
		root = Path(directory)
		case = dict(profile_eapi=api, defaults="", ebuild=recipe(api, makefile))
		cmd, env = prepare(root, case, tool, local_group, features="test")
		run = subprocess.run([*cmd, "test"], env=env, cwd=root, text=True, stdout=subprocess.PIPE,
			stderr=subprocess.STDOUT, timeout=60)
		return observation(run.returncode, run.stdout)


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use caller GID in the isolated pkgcore process")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run unprivileged")
	import portage
	import pkgcore

	events = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/phaseproto",
		"-run", "^TestPMSDefaultTestTarget$"], text=True)
	passed = {event.get("Test") for event in map(json.loads, events.splitlines()) if event["Action"] == "pass"}
	rows = []
	for api in EAPIS:
		if "TestPMSDefaultTestTarget/" + api not in passed:
			raise ValueError(f"missing Arise regression for {api}")
		for name, (makefile, expected) in CASES.items():
			row = dict(eapi=api, name=name, makefile=makefile, arise=expected)
			for tool, runner in (("portage", "ebuild"), ("pkgcore", "pebuild")):
				row[tool] = probe(api, makefile, runner, args.local_group)
				if expected != "abort" and row[tool] != expected:
					raise ValueError(f"failed control {row}")
			rows.append(row)
	print(json.dumps(dict(portage=portage.VERSION, pkgcore=pkgcore.__version__,
		local_group=args.local_group, rows=rows), indent=2))


if __name__ == "__main__":
	main()
