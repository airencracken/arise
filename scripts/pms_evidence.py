"""Export auditable Go events without build logs, environment variables or local paths."""
import argparse
from collections import Counter
import json
from pathlib import Path

from check_compatibility import CHECKS, EAPIS

PREFIX = "github.com/airencracken/arise/"


def required_cases():
	return {(PREFIX + package, name) for track in CHECKS.values()
		for package, names in track.items() for name in names}


def select(events, required):
	"""Require complete packages as well as individual successes across all three tracks."""
	needed = required | {(package, None) for package, _ in required}
	counts = Counter()
	selected = []
	for line in events:
		event = json.loads(line)
		key = event["Package"], event.get("Test")
		action = event["Action"]
		if action == "fail" or (action == "skip" and key in needed):
			raise ValueError(f"failed or skipped {key}")
		if key not in needed:
			continue
		if action == "pass":
			counts[key] += 1
		elif action != "output" or "PMS_TABLE " not in event["Output"]:
			continue
		selected.append({field: event[field] for field in ("Time", "Action", "Package", "Test", "Elapsed", "Output")
			if field in event and (field != "Output" or action == "output")})
	mismatches = sorted(f"{pkg} {name or '(package)'} passed {counts[pkg, name]} times"
		for pkg, name in needed if counts[pkg, name] != 1)
	if mismatches:
		raise ValueError(f"{len(mismatches)} required results missing or repeated. Expected one pass each. "
			+ ", ".join(mismatches[:5]))
	return selected


def guest_results(text):
	lines = [line.strip() for line in text.splitlines()]
	if "SELinux enforcing 1" not in lines or lines.count("PASS") != 1:
		raise ValueError("expected one completed enforcing guest run")
	if any(line.startswith(("--- FAIL:", "--- SKIP:", "FAIL")) for line in lines):
		raise ValueError("guest run had failures or skipped tests")
	for kind in ("Labels", "Ownership"):
		for api in EAPIS:
			case = f"TestPMSGuest{kind}/{api}"
			if sum(line.startswith(f"--- PASS: {case} (") for line in lines) != 1:
				raise ValueError(f"expected one pass for {case}")


def export(events, guest, destination):
	records = select(events, required_cases())
	guest_results(guest)
	lines = [line.strip() for line in guest.splitlines() if line.strip() in ("SELinux enforcing 1", "PASS")
		or line.strip().startswith("--- PASS: TestPMSGuest")]
	with (destination / "pms-run.jsonl").open("x") as out:
		for record in records:
			print(json.dumps(record, separators=(",", ":")), file=out)
	with (destination / "pms-guest.txt").open("x") as out:
		out.write("\n".join(lines) + "\n")


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("events", type=Path)
	parser.add_argument("guest", type=Path)
	parser.add_argument("directory", type=Path)
	args = parser.parse_args()
	with args.events.open() as events:
		export(events, args.guest.read_text(), args.directory)
