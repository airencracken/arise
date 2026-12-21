"""Record one comparison inside an already isolated benchmark root.

Run with an empty VDB, warm metadata caches and an existing Arise index.
Use the frozen Gentoo tree for search and the 20-choice fixture for plan.
Writes a portable event log to stdout only after cross-checking results.
"""
import argparse
import hashlib
import json
import math
import re
import shlex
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


COLUMNS, ROWS = 96, 24
FPS = 60
HOLD = 2 * FPS


def chapter_frames(events):
	# Include the frame that displays the final prompt and a reading pause.
	return math.ceil(events[-1][0] * FPS / 1_000_000) + 1 + HOLD


PROMPT = "\033[1;36mgentoo\033[0m \033[1;34m~\033[0m $ "
STATUS = re.compile(r"\x1b\]133;D;(\d+)\x07")
CSI = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]")
ASSIGN = "targets=(=dev-libs/shared{0..19}-2 app-misc/client)"


def confirmed_status(data, code):
	# Some tools also emit OSC 133. Require Bash's marker at the prompt
	# and reject conflicting statuses earlier in the command output.
	return data.endswith(f"\033]133;D;{code}\007" + PROMPT) and set(STATUS.findall(data)) == {str(code)}


def shell_line(workload, args):
	if workload == "search":
		return "time " + shlex.join(args)
	return "time " + shlex.join(args[:-len(TARGETS)]) + ' "${targets[@]}"'


def parse_output(workload, events):
	"""Reassemble split PTY reads. Keep the receipt timestamp of each line."""
	rows = []
	data = ""
	for stamp, chunk in events:
		data += chunk
		while "\n" in data:
			line, data = data.split("\n", 1)
			line = CSI.sub("", line).strip()
			if workload == "plan":
				match = ACTION.match(line)
				if not match and line.startswith("["):
					raise ValueError(f"Unexpected action: {line}")
			else:
				match = SEARCH.fullmatch(line)
			if match:
				rows.append([stamp, match[1]])
	return rows


def record(workload, batch, warmup):
	"""Use a real interactive Bash. Record only bytes received from its PTY."""
	import codecs
	import os
	import pty
	import select
	import termios

	pid, fd = pty.fork()
	if pid == 0:
		termios.tcsetwinsize(0, (ROWS, COLUMNS))
		os.environ.update(TERM="xterm-256color", HISTFILE="/dev/null", PS1=PROMPT,
			PROMPT_COMMAND=r"""printf '\033]133;D;%s\007' "$?" """,
			TIMEFORMAT="\033[1;33mreal  %3R s\033[0m")
		os.execlp("bash", "bash", "--noprofile", "--norc", "--noediting", "-i")
	decoder = codecs.getincrementaldecoder("utf8")()
	start = time.monotonic_ns()

	def elapsed():
		return (time.monotonic_ns() - start) // 1000

	def read():
		if not select.select([fd], [], [], 60)[0]:
			raise TimeoutError("shell did not respond")
		chunk = os.read(fd, 65536)
		if not chunk:
			raise EOFError("shell closed")
		return [elapsed(), decoder.decode(chunk)]

	def prompt():
		output = []
		data = ""
		while not data.endswith(PROMPT):
			event = read()
			output.append(event)
			data += event[1]
		if not confirmed_status(data, 0):
			raise RuntimeError(f"Terminal command failed: {data[-600:]}")
		return output

	def type_line(line):
		# Wait only while entering text. From Enter to the prompt, capture
		# every output event immediately, including carriage returns.
		for char in line:
			os.write(fd, char.encode())
			events.append(read())
			if not warmup:
				time.sleep(.022)
		begin = elapsed()
		os.write(fd, b"\n")
		response = prompt()
		events.extend(response)
		return begin, response

	try:
		events = prompt()
		if workload == "plan":
			type_line(ASSIGN)
		runs = []
		for args in batch:
			if not warmup:
				time.sleep(1.35 if runs else .4)
			begin, response = type_line(shell_line(workload, args))
			rows = parse_output(workload, response)
			runs.append(dict(argv=args, start_us=begin, end_us=response[-1][0],
				exit_code=0, rows=rows))
		return runs, events
	finally:
		os.close(fd)
		os.waitpid(pid, 0)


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


TOOLS = {"arise": ("arise", "arise"), "portage": ("emerge", "emerge"), "pkgcore": ("pquery", "pmerge")}
OSC = re.compile(r"\x1b\][^\x07]*\x07")


def transcript(events):
	"""Strip terminal styling and titles from the complete shell session."""
	raw = "".join(chunk for _, chunk in events)
	# Keep the final line when a progress spinner is overwritten.
	plain = CSI.sub("", OSC.sub("", raw)).replace("\r\n", "\n")
	return "\n".join(line.rsplit("\r", 1)[-1].rstrip() for line in plain.split("\n")).rstrip()


def verify_session(data):
	name = data["workload"]
	verify(name, data["runs"])
	if (data["columns"], data["rows"]) != (COLUMNS, ROWS):
		raise ValueError("Unexpected terminal dimensions")
	for tool, batch in data["runs"].items():
		events = data["sessions"][tool]
		times = [stamp for stamp, _ in events]
		if not times or times != sorted(times) or times[0] < 0 or times[-1] != batch[-1]["end_us"]:
			raise ValueError(f"Invalid terminal timeline for {tool}")
		if name == "plan" and ASSIGN not in transcript(events):
			raise ValueError("Missing target list")
		previous = 0
		for run in batch:
			start, end = run["start_us"], run["end_us"]
			entered = transcript([(t, s) for t, s in events if previous < t < start])
			output = [(t, s) for t, s in events if start <= t <= end]
			raw = "".join(s for _, s in output)
			if not entered.endswith(shell_line(name, run["argv"])) or not confirmed_status(raw, 0):
				raise ValueError(f"Unexpected command or exit status for {tool}")
			if parse_output(name, output) != run["rows"] or not re.search(r"real  [0-9]+\.[0-9]{3} s", transcript(output)):
				raise ValueError(f"Terminal output mismatch for {tool}")
			previous = end


def recording_digest(version, sessions):
	return hashlib.sha256(json.dumps([version, sessions]).encode()).hexdigest()


def verified_terminal(data):
	events = data["events"]
	stamps = [stamp for stamp, _ in events]
	if not stamps or stamps != sorted(stamps) or stamps[0] < 0:
		raise ValueError("Invalid recovery timeline")
	commands = data["commands"]
	for i, (start, command, code) in enumerate(commands):
		end = commands[i + 1][0] if i + 1 < len(commands) else stamps[-1] + 1
		output = "".join(s for t, s in events if start <= t < end)
		if not output.startswith(command + "\r\n") or not confirmed_status(output, code):
			raise ValueError("Recovery command disagrees with the terminal capture")
	return events


def recovery_session(data):
	events = verified_terminal(data)
	commands = data["commands"]
	world = "time emerge -puDN --complete-graph --backtrack=20 @world"
	checks = [(command, code) for _, command, code in commands if command.startswith("time emerge")]
	if checks != [(world + " > before 2>&1", 1), (world + " > after 2>&1", 0)]:
		raise ValueError("Expected the same failed and successful world preview")
	text = transcript(events)
	for evidence in ("emerge exit 1", "Invalid atom", "${LLVM_MAJOR}", "arise doctor vdb",
			"18 invalid dependency fields in 8 packages", "--pretend --save-plan ./repair.json",
			"Rebuild each reconstructed package", "--approve-plan ./repair.json",
			"Repaired metadata for 8 packages", "No invalid records found", "emerge exit 0",
			"These are the packages that would be merged", "\n131\n"):
		_, marker, text = text.partition(evidence)
		if not marker:
			raise ValueError(f"Missing or out-of-order recovery evidence: {evidence}")
	return events


def interruption_session(data, name):
	events = verified_terminal(data)
	kind = "binary" if name == "binary" else "ebuild"
	if [code for _, _, code in data["commands"]] != [137, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0]:
		raise ValueError("Unexpected interruption or recovery status")
	if ("--usepkgonly" in data["commands"][0][1]) != (name == "binary"):
		raise ValueError("Wrong package mode")
	text = transcript(events)
	active = re.search(r"^Active  \|  (operation-\d+)\n  Package records  app-misc/bravo-1$", text, re.M)
	if not active:
		raise ValueError("Expected the interrupted package in the active journal")
	journal = active[1]
	for item in ("Test interruption after payload sync, before journal commit", "1 active journal.", active[0],
			"cannot resume: active package journal", f"Would roll back {journal} under /. No files changed.",
			f"Recovered {journal}. Rolled back 5 recorded paths under /.",
			"Resuming 2 packages", f"[{kind}  N",
			"app-misc/bravo-1:0::gentoo", "app-misc/charlie-1:0::gentoo",
			"All package transactions committed successfully.", "app-misc/alpha\napp-misc/bravo\napp-misc/charlie",
			"3 records checked", "No invalid records found"):
		_, marker, text = text.partition(item)
		if not marker:
			raise ValueError(f"Missing or out-of-order {name} evidence: {item}")
	return events


KEY_US = 100_000


def exchanges(events):
	"""Split Bash prompt, character echoes, and Enter through the next prompt."""
	prompt = []
	iterator = iter(events)
	for event in iterator:
		prompt.append(event)
		if "".join(s for _, s in prompt).endswith(PROMPT):
			break
	yield prompt
	for first in iterator:
		typing, response = [first], []
		for event in iterator:
			if event[1].startswith("\r\n"):
				response.append(event)
				break
			typing.append(event)
		if not response:
			raise ValueError("Missing Enter in terminal session")
		while not "".join(s for _, s in response).endswith(PROMPT):
			event = next(iterator, None)
			if event is None:
				raise ValueError("Incomplete terminal response")
			response.append(event)
		yield typing, response


def paced_sessions(sessions, *, reading_us=0):
	"""Synchronize Enter across a row. Never stretch a command's response."""
	streams = [exchanges(events) for events in sessions]
	output = [next(stream) for stream in streams]
	ends = [events[-1][0] for events in output]
	starts = []
	for group in zip(*streams, strict=True):
		# Each shell echoes one character at a time. Stretch shorter commands
		# over the same typing window. Keep at least 1.5 seconds to read the last output.
		pause = 500_000
		if starts:
			gaps = [typing[0][0] - previous for (typing, _), previous in zip(group, ends)]
			pause = max(1_500_000, *gaps)
		start = max(events[-1][0] for events in output) + pause
		enter = start + max(len(typing) for typing, _ in group) * KEY_US
		span = enter - start - KEY_US
		starts.append(start)
		ends = []
		for events, (typing, response) in zip(output, group):
			for i, (_, char) in enumerate(typing):
				if len(char) != 1:
					raise ValueError("Expected one echoed keystroke")
				events.append([start + i * span // max(1, len(typing)-1), char])
			events.extend([enter + stamp - response[0][0], chunk] for stamp, chunk in response)
			ends.append(response[-1][0])
	# Hold the quicker tools on their final prompt until all are done.
	finish = max(events[-1][0] for events in output) + reading_us
	for events in output:
		if events[-1][0] != finish:
			events.append([finish, ""])
	return output, starts


def arise_world_session(data, *, repair):
	"""Verify operator commands, exit codes, and the limits of each preview."""
	events = verified_terminal(data)
	log = "after" if repair else "before"
	expected = []
	evidence = []
	if repair:
		expected = [
			("arise doctor vdb > diagnosis", 1),
			("sed -n '1,3p; /llvm-core/p' diagnosis", 0),
			("arise --pretend --save-plan ./review-plan.json maintain vdb --fix --from-repo /mnt", 0),
			("arise --approve-plan ./review-plan.json maintain vdb --fix --from-repo /mnt > result", 0),
			("tail -2 result", 0),
			("arise doctor vdb", 0),
		]
		evidence.extend(["18 invalid dependency fields in 8 packages", "18 fields across 8 packages",
			"Rebuild each reconstructed package", "Repaired metadata for 8 packages",
			"Restoring metadata cannot add missing backends.", "No invalid records found"])
	expected.extend([
		(f"time arise -puDN --complete-graph --backtrack=20 @world > {log} 2>&1", 0),
		('echo "arise exit $?"', 0),
		(f"sed -n '/^Proposed/p;/^Total/p;/pre-existing/p;s/ actions because.*/ actions/p' {log}", 0),
	])
	if [(cmd, code) for _, cmd, code in data["commands"]] != expected:
		raise ValueError("Unexpected commands in Arise world preview")
	evidence.extend(["arise exit 0", "142 install, 0 uninstall, 0 conflicts",
		f"{39 if repair else 27} pre-existing validation issues remain", "Partial @world update: deferred 13 actions"])
	text = transcript(events)
	for line in evidence:
		_, found, text = text.partition(line)
		if not found:
			raise ValueError(f"Missing world evidence: {line}")
	return events


def recordings(folder):
	parts = [json.loads((folder / f"{name}.json").read_bytes()) for name in ("search", "plan")]
	for name, part in zip(("search", "plan"), parts):
		if part["workload"] != name:
			raise ValueError("Unexpected recording")
		verify_session(part)
		aligned, _ = paced_sessions(part["sessions"].values())
		part["sessions"] = dict(zip(part["sessions"], aligned))
	for key, tools in TOOLS.items():
		versions = [part["versions"][tool] for tool, part in zip(tools, parts)]
		if versions[0] != versions[1]:
			raise ValueError(f"Inconsistent versions for {key}")
		sessions = [part["sessions"][tool] for tool, part in zip(tools, parts)]
		yield key, versions[0], sessions, [("Search", 0), ("Plan", chapter_frames(sessions[0])/FPS)]
	trials = {name: json.loads((folder / f"{name}.json").read_bytes()) for name in ("source", "binary")}
	aligned, starts = paced_sessions(interruption_session(data, name) for name, data in trials.items())
	for name, events in zip(trials, aligned):
		yield name, trials[name]["version"], [events], [
			("Interruption", 0), ("Rollback", starts[4]/1e6), ("Resume", starts[6]/1e6)]
	recovery = json.loads((folder / "recovery.json").read_bytes())
	# Cut at the first prompt before any repair. Preserve the full earlier
	# capture as downloadable evidence of the separate Portage retry.
	before = [event for event in recovery_session(recovery) if event[0] < recovery["commands"][3][0]]
	world = json.loads((folder / "world.json").read_bytes())
	aligned, _ = paced_sessions([before, arise_world_session(world, repair=False)], reading_us=5_000_000)
	# Jump to the results, skipping the commands used to extract them.
	commands = exchanges([event for event in aligned[1] if event[1]])
	next(commands)
	_, status, details = [response[0][0] for _, response in commands]
	jumps = [("Preview", 0), ("Exit codes", status/1e6), ("Details", details/1e6)]
	yield "recovery", recovery["version"].split(" / ")[-1].strip(), [aligned[0]], jumps
	yield "world", world["version"], [aligned[1]], jumps
	repair = json.loads((folder / "repair.json").read_bytes())
	sessions, starts = paced_sessions([arise_world_session(repair, repair=True)], reading_us=5_000_000)
	yield "repair", repair["version"], sessions, [
		("Diagnosis", 0), ("Preview repair", starts[2]/1e6), ("Apply", starts[3]/1e6),
		("Recheck", starts[5]/1e6), ("World plan", starts[6]/1e6)]


def samples(workload, batches):
	"""Repeat the video workload without a terminal or scripted typing."""
	rounds = []
	reference = None
	for i in range(6):
		order = list(batches)
		if i % 2:
			order.reverse()
		elapsed = {}
		results = {}
		for tool in order:
			elapsed[tool], results[tool] = [], []
			for args in batches[tool]:
				start = time.monotonic_ns()
				proc = subprocess.run(args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, check=True)
				duration = time.monotonic_ns() - start
				rows = [item for _, item in parse_output(workload, [(0, proc.stdout)])]
				if not rows or len(rows) != len(set(rows)):
					raise ValueError(f"Missing or duplicate output from {tool}")
				elapsed[tool].append(round(duration / 1e6, 3))
				results[tool].append(set(rows))
		if reference is None:
			reference = results["emerge"] if workload == "search" else [PLAN]
		if any(rows != reference for rows in results.values()):
			raise ValueError(f"Mismatched {workload} results in round {i}")
		rounds.append(elapsed)
	return rounds


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("workload", choices=["search", "plan"])
	parser.add_argument("--samples", action="store_true", help="one warm-up and five rounds, milliseconds per process")
	args = parser.parse_args()
	workload = args.workload
	batches = commands(workload)
	if args.samples:
		print(json.dumps(samples(workload, batches), indent=2))
		return
	versions = {}
	for tool in batches:
		version = subprocess.check_output([tool, "--version"], text=True)
		versions[tool] = version.splitlines()[0].split(" (")[0]
	for warmup in (True, False):
		runs, sessions = {}, {}
		for tool, batch in batches.items():
			runs[tool], sessions[tool] = record(workload, batch, warmup)
		verify(workload, runs)
	data = dict(workload=workload, versions=versions, runs=runs,
		columns=COLUMNS, rows=ROWS, sessions=sessions)
	verify_session(data)
	print(json.dumps(data, indent=2))


if __name__ == "__main__":
	main()
