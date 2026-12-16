"""Collect header observations without sourcing the ebuilds."""
import json
from pathlib import Path
import subprocess

from check_compatibility import EAPIS, discrepancies, header_cases

MODULE = "github.com/airencracken/gentooling"


def compare(cases, portage, pkgcore):
	rows = []
	seen = set()
	for case, p, k in zip(cases, portage, pkgcore, strict=True):
		api = case["eapi"]
		source, = case["args"]
		if api not in EAPIS or case["op"] != "eapi-header" or (api, source) in seen:
			raise ValueError(f"invalid or repeated input {case['id']}")
		if case["id"] != p["id"] or p["id"] != k["id"]:
			raise ValueError(f"adapter responses out of order for {case['id']}")
		seen.add((api, source))
		rows.append(dict(eapi=api, source=source, arise=case["want"], portage=p["got"], pkgcore=k["got"]))
	for api in EAPIS:
		if sum(row["eapi"] == api for row in rows) != len(header_cases(api)):
			raise ValueError(f"incomplete EAPI {api} corpus")
	return rows


def main():
	def run(*args, data=None):
		return subprocess.check_output(args, text=True, input=data)

	# Attribute the corpus answers to Arise only after both its in-memory
	# and streaming readers have produced every required observation.
	output = run("go", "test", "-count=1", "-json", "./internal/ebuild", "-run", "^TestPMSEAPIHeaders$")
	required = {case for api in EAPIS for case in header_cases(api)}
	if discrepancies(list(map(json.loads, output.splitlines())), required):
		raise ValueError("missing or failed Arise header checks")
	path = Path(run("go", "list", "-m", "-f", "{{.Dir}}", MODULE).strip())
	adapter = path / "cmd/pmscheck/eapi_reference.py"
	raw = run("go", "run", MODULE + "/cmd/pmscheck", "-op", "eapi-header", "-export")

	def observations(manager):
		output = run("python3.14", "-I", "-B", str(adapter), manager, data=raw)
		return map(json.loads, output.splitlines())

	rows = compare(map(json.loads, raw.splitlines()), observations("portage"), observations("pkgcore"))
	versions = run("python3.14", "-I", "-B", "-c",
		"import portage, pkgcore; print(portage.VERSION, pkgcore.__version__)").split()
	report = dict(portage=versions[0], pkgcore=versions[1],
		gentooling=run("go", "list", "-m", "-f", "{{.Version}}", MODULE).strip())
	print(json.dumps(report)[:-1] + ', "rows": [')
	print(",\n".join(json.dumps(row) for row in rows))
	print("]}")


if __name__ == "__main__":
	main()
