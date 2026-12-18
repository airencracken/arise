"""Record one comparison inside an already isolated benchmark root.

Run with an empty VDB, warm metadata caches and an existing Arise index.
Use the frozen Gentoo tree for search and the 20-choice fixture for plan.
Writes a portable event log to stdout only after cross-checking results.
"""
import argparse
import json
import re
import subprocess
import time

TERMS = ("firefox", "chromium", "thunderbird")
TARGETS = [f"=dev-libs/shared{i}-2" for i in range(20)] + ["app-misc/client"]
PLAN = {f"dev-libs/shared{i}-2" for i in range(20)} | {
	f"app-misc/second{i}-1" for i in range(20)} | {"app-misc/client-1"}
SEARCH = re.compile(r"^(?:\*\s+)?([\w+.-]+/[\w+.-]+)(?:\s+\[ Masked \])?$")
ACTION = re.compile(r"^\[ebuild\s+N\s*\]\s+(\S+?)(?=[:\s]|$)")


def commands(workload):
	if workload == "search":
		return {
			"emerge": [["emerge", "--search", "--quiet", q] for q in TERMS],
			"pquery": [["pquery", "--unfiltered", "-n", f"*{q}*"] for q in TERMS],
			"arise": [["arise", "search", q] for q in TERMS],
		}
	options = ["-puDN", "--complete-graph", "--backtrack=100"]
	return {
		"emerge": [["emerge", *options, *TARGETS]],
		"pmerge": [["pmerge", "-puDN", "--disable-resolver-target-sorting", *TARGETS]],
		"arise": [["arise", *options, *TARGETS]],
	}


def record(workload, batch):
	events = []
	start = time.perf_counter_ns()

	def elapsed():
		return (time.perf_counter_ns() - start) // 1000

	for args in batch:
		lines = []
		begin = elapsed()
		with subprocess.Popen(args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as child:
			for line in child.stdout:
				lines.append((elapsed(), line.decode().strip()))
			status = child.wait()
			end = elapsed()
		if status:
			raise RuntimeError(f"{args[0]} exited {status}: {lines[-5:]}")
		events.append((args, begin, end, status, lines))

	# Parse outside the measurement. Save identities and receipt times only.
	runs = []
	for args, begin, end, status, lines in events:
		rows = []
		for stamp, line in lines:
			if workload == "plan":
				match = ACTION.match(line)
				if not match and line.startswith("["):
					raise ValueError(f"Unexpected action: {line}")
			else:
				match = SEARCH.fullmatch(line)
			if match:
				rows.append([stamp, match[1]])
		runs.append(dict(argv=args, start_us=begin, end_us=end, exit_code=status, rows=rows))
	return runs


def verify(workload, runs):
	if workload not in ("search", "plan") or list(runs) != list(commands(workload)):
		raise ValueError("Unexpected workload or programs")
	for tool, expected in commands(workload).items():
		if [run["argv"] for run in runs[tool]] != expected:
			raise ValueError(f"Unexpected commands for {tool}")
		previous = 0
		for i, run in enumerate(runs[tool]):
			times = [previous, run["start_us"], *(stamp for stamp, _ in run["rows"]), run["end_us"]]
			if run["exit_code"] != 0 or times != sorted(times) or times[-1] <= times[1]:
				raise ValueError(f"Failed command or invalid times for {tool}")
			previous = times[-1]
			items = [item for _, item in run["rows"]]
			reference = {item for _, item in runs["emerge"][i]["rows"]} if workload == "search" else PLAN
			if not items or len(items) != len(reference) or set(items) != reference:
				raise ValueError(f"Unmatched results for {tool}: {items}")
			if workload == "search" and not all(TERMS[i] in item.split("/")[1] for item in items):
				raise ValueError(f"Unexpected names for {tool}")


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("workload", choices=["search", "plan"])
	workload = parser.parse_args().workload
	batches = commands(workload)
	versions = {}
	for tool in batches:
		version = subprocess.check_output([tool, "--version"], text=True)
		versions[tool] = version.splitlines()[0].split(" (")[0]
	for _ in range(2):  # One warm-up, then one recorded take per tool.
		runs = {tool: record(workload, batch) for tool, batch in batches.items()}
		verify(workload, runs)
	print(json.dumps(dict(workload=workload, versions=versions, runs=runs), indent=2))


if __name__ == "__main__":
	main()
