"""Compare six phase-entry visibility checks with unprivileged ebuild and pebuild."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from compare_phase_environment import MODULE, PHASES, probe
from pms_review import QUEUE

PROBE = r'''
DESCRIPTION="Variable visibility"
HOMEPAGE="https://example.org/"
SLOT=0
KEYWORDS="amd64"
LICENSE="MIT"
SRC_URI=""
observe() {
	local phase=$1 key value state
	shift
	for key in "$@"; do
		if value=$(/usr/bin/printenv "$key"); then
			state=exported
			if [[ ! -v $key ]]; then state=child_only
			elif [[ $value != "${!key}" ]]; then state=different
			fi
		elif [[ $? != 1 ]]; then die "printenv failed"
		elif [[ -v $key ]]; then state=shell_only
		else state=absent
		fi
		printf 'PMS_VIS %s %s %s\n' "$phase" "$key" "$state"
	done
}
'''


def fixture(api, rows):
	body = "EAPI=" + api + "\n" + PROBE
	expected = {}
	for phase in PHASES:
		row, = [r for r in rows if r["eapi"] == api and r["phase"] == phase]
		names = []
		for kind in ("exported", "shell_only", "inaccessible"):
			for key in row.get(kind, []):
				if not re.fullmatch("[A-Z][A-Z_]*", key) or key in names:
					raise ValueError(f"invalid name {key!r} in {phase}")
				names.append(key)
				expected[phase, key] = "absent" if kind == "inaccessible" else kind
		action = {"src_unpack": 'mkdir -p "$S" || die;', "src_prepare": "eapply_user;"}.get(phase, "")
		body += f"{phase}() {{ observe {phase} {' '.join(names)}; {action} }}\n"
	return dict(eapi=api, profile_eapi=api, defaults="", ebuild=body), expected


def observation(code, log, expected):
	text = re.sub(r"\x1b\[[0-9;]*m", "", log)
	seen = []
	differences = []
	for line in text.splitlines():
		if not line.startswith("PMS_VIS "):
			continue
		_, phase, key, state = line.split()
		seen.append((phase, key))
		if (phase, key) not in expected or state not in ("absent", "shell_only", "exported", "child_only", "different"):
			raise ValueError(f"unexpected marker {line}")
		if state != expected[phase, key]:
			differences.append(dict(phase=phase, name=key, expected=expected[phase, key], observed=state))
	if code or not expected or seen != list(expected):
		raise ValueError(f"incomplete or failed variable probe, exit {code}: {text[-500:]}")
	return differences


def main():
	import pkgcore
	import portage

	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--local-group", action="store_true", help="use caller GID for temporary pkgcore directories")
	args = parser.parse_args()
	if os.geteuid() == 0:
		parser.error("run as an unprivileged user")
	version = subprocess.check_output(["go", "list", "-m", "-f", "{{.Version}}", MODULE], text=True).strip()
	data = subprocess.check_output(["go", "run", MODULE + "/cmd/pmsvars"])
	if data != QUEUE.with_name("pms-variables.jsonl").read_bytes():
		raise ValueError("download differs from the pinned Gentooling corpus")
	rows = list(map(json.loads, data.splitlines()))
	events = subprocess.check_output(["go", "test", "-count=1", "-json", "./internal/phaseproto",
		"-run", "^TestPMSPhaseVariables$/^[789]$/^(" + "|".join(PHASES) + ")$/^native$"], text=True)
	passed = {e["Test"] for e in map(json.loads, events.splitlines()) if e["Action"] == "pass" and "Test" in e}
	results = []
	for api in "789":
		case, expected = fixture(api, rows)
		if not all(f"TestPMSPhaseVariables/{api}/{phase}/native" in passed for phase in PHASES):
			raise ValueError(f"missing Arise evidence for EAPI {api}")
		result = dict(eapi=api, checks=len(expected), arise="pass")
		for tool in ("ebuild", "pebuild"):
			with tempfile.TemporaryDirectory() as directory:
				code, log = probe(Path(directory), case, tool, args.local_group)
				result[tool] = observation(code, log, expected)
		results.append(result)
	print(json.dumps(dict(gentooling=version, portage=portage.VERSION, pkgcore=pkgcore.__version__,
		local_group=args.local_group, phases=PHASES, rows=results), indent=2))


if __name__ == "__main__":
	main()
