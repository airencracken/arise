"""Compare the same make.defaults substitutions in three profile readers."""
from collections import defaultdict
from datetime import date
import json
from pathlib import Path
import subprocess

from check_compatibility import discrepancies, profile_cases, EAPIS

MODULE = "github.com/airencracken/gentooling"


def checked_rows(cases, portage, pkgcore):
	# Merge editions only if the inputs and all three answers agree.
	groups = defaultdict(list)
	seen = set()
	for case, a, b in zip(cases, portage, pkgcore, strict=True):
		api, args = case["eapi"], tuple(case["args"])
		if case["op"] != "profile-stack" or api not in EAPIS or (api, args) in seen:
			raise ValueError(f"unexpected or duplicate profile case {case['id']}")
		if case["id"] != a["id"] or case["id"] != b["id"]:
			raise ValueError(f"misaligned profile answers for {case['id']}")
		seen.add((api, args))
		values = (case["want"], a["got"], b["got"])
		if not all(v.startswith("value=") for v in values):
			raise ValueError(f"missing value for {case['id']}")
		groups[args, *values].append(api)
	return [dict(eapis=apis, args=args, arise=expected[6:], portage=a[6:], pkgcore=b[6:])
		for (args, expected, a, b), apis in groups.items()]


def main():
	# A passing Arise test checks the exact corpus answer in both config
	# loading and inspection. Refuse to attribute expectations to a failed run.
	def run(*args, data=None):
		return subprocess.check_output(args, text=True, input=data)

	events = list(map(json.loads, run("go", "test", "-count=1", "-json", "./internal/portage",
		"-run", "^TestPMSProfileCorpus$").splitlines()))
	required = {case for api in EAPIS for case in profile_cases(api)}
	if discrepancies(events, required):
		raise ValueError("missing or failed profile fixtures")
	source = run("go", "run", MODULE + "/cmd/pmscheck", "-op", "profile-stack", "-export")
	cases = list(map(json.loads, source.splitlines()))
	for api in EAPIS:
		if sum(r["eapi"] == api for r in cases) != len(profile_cases(api)):
			raise ValueError(f"unexpected EAPI {api} corpus size")
	directory = Path(run("go", "list", "-m", "-f", "{{.Dir}}", MODULE).strip())
	adapter = directory / "cmd/pmscheck/profile_reference.py"

	def answers(manager):
		out = run("python3.14", "-I", "-B", str(adapter), manager, data=source)
		return list(map(json.loads, out.splitlines()))

	rows = checked_rows(cases, answers("portage"), answers("pkgcore"))
	versions = run("python3.14", "-I", "-B", "-c",
		"import portage, pkgcore; print(portage.VERSION, pkgcore.__version__)").strip().split()
	portage, pkgcore = versions
	meta = dict(schema=1, date=date.today().isoformat(), portage=portage, pkgcore=pkgcore,
		gentooling=run("go", "list", "-m", "-f", "{{.Version}}", MODULE).strip())
	print(json.dumps(meta)[:-1] + ', "rows": [')
	print(",\n".join(json.dumps(row) for row in rows))
	print("]}")


if __name__ == "__main__":
	main()
