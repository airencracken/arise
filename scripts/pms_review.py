"""Inspect outstanding PMS reviews and resolve their starting tests."""
import argparse
import collections
import csv
import hashlib
from pathlib import Path

from check_compatibility import CHECKS, EAPIS

ROOT = Path(__file__).resolve().parents[1]
QUEUE = ROOT / "docs" / "compatibility" / "pms-review.tsv"
PACKAGES = {case: pkg for pkg, cases in CHECKS["pms"].items() for case in cases}


def read_queue():
	with QUEUE.open(encoding="utf-8", newline="") as stream:
		return list(csv.DictReader(stream, delimiter="\t"))


# SHA-256 of the sorted edition/section/line/occurrence/word identifiers in
# the 175-row source inventory at ed86349. Review outcomes can change freely.
BASELINE = "2c4b80717f0feb785ee8e40dd1d326c0c8471987ed82a0b9fdebac1f1a366afe"


def validate(rows):
	seen = set()
	sources = []
	if not rows:
		raise ValueError("empty PMS queue")
	for n, row in enumerate(rows, 2):
		key = tuple(row[k] for k in ("EAPI", "Section", "Line", "Occurrence"))
		if key in seen:
			raise ValueError(f"row {n} duplicates {key}")
		seen.add(key)
		if None in row or not all(row.values()) or row["EAPI"] not in EAPIS:
			raise ValueError(f"row {n} has incomplete or invalid fields")
		sources.append("/".join((*key, row["Word"])))
		status, case = row["Status"], row["Case"]
		if status not in ("probe", "interpret", "missing", "checked"):
			raise ValueError(f"row {n} has unknown status {status}")
		if case not in PACKAGES and (status != "missing" or case != "-"):
			raise ValueError(f"row {n} has no required PMS case {case}")
		if any(api in case.split("/") and api != row["EAPI"] for api in EAPIS):
			raise ValueError(f"row {n} cites the wrong EAPI")
		if status == "checked":
			record = (ROOT / row["Evidence"].split("#", 1)[0]).resolve()
			if not record.is_relative_to(ROOT) or not record.is_file():
				raise ValueError(f"row {n} needs a review record in the repository")
	if hashlib.sha256("\n".join(sorted(sources)).encode()).hexdigest() != BASELINE:
		raise ValueError("source inventory differs from the 175-reference baseline")


def main():
	rows = read_queue()
	parser = argparse.ArgumentParser(description=__doc__)
	try:
		validate(rows)
	except ValueError as err:
		parser.error(str(err))
	work = list(dict.fromkeys(r["Work"] for r in rows))
	parser.add_argument("work", nargs="?", choices=work)
	parser.add_argument("--eapi", choices=EAPIS)
	parser.add_argument("--require-closed", action="store_true", help="fail if any selected review remains open")
	args = parser.parse_args()
	selected = [r for r in rows if (not args.work or args.work == r["Work"])
			and (not args.eapi or args.eapi == r["EAPI"])]
	if not selected:
		parser.error("no reviews for that selection")
	pending = [r for r in selected if r["Status"] != "checked"]
	print(f"{len(pending)} open out of {len(selected)} PMS references")
	if not args.work:
		for group in dict.fromkeys(r["Work"] for r in selected):
			counts = collections.Counter(r["EAPI"] for r in pending if r["Work"] == group)
			print(f"{group:10} {counts.total():3} open  " + "  ".join(
				f"EAPI {api} = {counts[api]}" for api in EAPIS if not args.eapi or args.eapi == api))
	else:
		for r in pending:
			print(f"PMS {r['EAPI']} §{r['Section']} line {r['Line']}.{r['Occurrence']} "
				f"({r['Word']}, {r['Status']})  {r['Question']}")
			if r["Case"] in PACKAGES:
				print(f"  ./{PACKAGES[r['Case']]}  {r['Case']}")
	return int(args.require_closed and bool(pending))


if __name__ == "__main__":
	raise SystemExit(main())
