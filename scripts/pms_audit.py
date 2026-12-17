"""Reconcile the pre-queue review, the 175 follow-ups and optional Go results."""
import argparse
import collections
import csv
import hashlib
from html.parser import HTMLParser
import json
import re
from pathlib import Path

from check_compatibility import CHECKS, EAPIS
import pms_variables
import pms_details
import pms_passages
import pms_evidence
from pms_evidence import guest_results
from pms_review import QUEUE, read_queue, validate

# A case name may be used in more than one package. Require every match.
PACKAGES = collections.defaultdict(set)
for package, tests in CHECKS["pms"].items():
	for test in tests:
		PACKAGES[test].add(package)

PASSAGES_HASH = "26bae85170883559911f535d1912df012972cfe3ac71325536cef39390117ea4"
STEPS_HASH = "f52d39a9930542c3271726ca684827fd864d578cfb880b8a6c1d64acfa5d325b"
REVIEW_HASH = "8cced4a3023d1a075957ddda6924fbd7f00780eda76f97985416adbb0b94cd40"
PRIOR_HASH = "2de50abd95e87f4b9c353cd57f0fde7fe0be336bf796c5e9020e2057924c1e02"
PRIOR = QUEUE.with_name("pms-prior.tsv")
SNAPSHOTS = {
	"7": "a3c117ed35bb001d0a8b4b6aff7901b650d6a237593ec6a2d8c4bf1f0175f970",
	"8": "0ace23e304d49b7b64e2cd4b991d4475e56ab291dca24bcf5717ddb8954dfe30",
	"9": "0aa364715238d4f6b4a844c47805199e217f264bae874d36fa146634e7ed0f78",
}
EXCLUSIONS = {"Ebuild author", "Repository author", "Implementation alternative", "Introduction",
	"Legacy EAPIs only", "Naming convention", "Optional legacy functionality"}
KEY = ("EAPI", "Section", "Line", "Occurrence", "Word")


class Source(HTMLParser):
	"""Locate the original text tokens before the appendices in the frozen editions."""

	def __init__(self, api):
		super().__init__()
		self.api = api
		self.section = None
		self.done = False
		self.lines = collections.Counter()
		self.keys = set()
		self.captions = set()
		self.caption = False

	def handle_starttag(self, tag, attrs):
		attr = dict(attrs)
		if attr.get("class") == "appendixHead":
			self.done = True
		self.caption = attr.get("class") == "id"
		match = re.fullmatch(r"x1-\d+000((?:[2-9]|1[0-4])(?:\.\d+)*)", attr.get("id", ""))
		if match:
			self.section = match[1]

	def handle_data(self, data):
		if self.done or self.section is None:
			return
		if self.caption:
			match = re.match(r"(Table|Algorithm|Listing)\s+(\d+\.\d+)", data)
			if match:
				self.captions.add((match[1], match[2]))
			self.caption = False
		for offset, line in enumerate(data.splitlines()):
			for word in re.findall(r"\b(?:must|shall|should)\b", line, re.I):
				number = self.getpos()[0] + offset
				self.lines[number] += 1
				self.keys.add((self.api, self.section, str(number), str(self.lines[number]), word.lower()))


def case_families():
	families = collections.defaultdict(set)
	for case, packages in PACKAGES.items():
		name = case.split("/")[0].removeprefix("TestPMS")
		edition = re.search(r"/(?:EAPI-)?([789])(?:/|$)", case)
		for api in EAPIS:
			if not edition or edition[1] == api:
				families[api, name].update((package, case) for package in packages)
	return families


def structures(rows):
	"""Expand edition-specific chapter.item ranges and bind related test families."""
	headings = {api: set() for api in EAPIS}
	cases = set()
	families = case_families()
	for row in rows:
		names = row["Related PMS tests"].split()
		if not names or row["Kind"] not in ("Table", "Algorithm", "Listing"):
			raise ValueError(f"invalid numbered material {row}")
		for api in EAPIS:
			if row[api] == "-":
				continue
			for part in row[api].split(","):
				chapter, span = part.split(".")
				start, _, end = span.partition("-")
				if int(start) > int(end or start):
					raise ValueError(f"reversed range {part}")
				for n in range(int(start), int(end or start) + 1):
					ref = row["Kind"], f"{chapter}.{n}"
					if ref in headings[api]:
						raise ValueError(f"duplicate {api} {ref}")
					headings[api].add(ref)
			for name in names:
				selected = families[api, name]
				if not selected:
					raise ValueError(f"no PMS cases for {name} in EAPI {api}")
				cases.update(selected)
	return headings, cases


def sources(directory, headings, cells, conditions, notes, prose, steps, passages, show):
	keys = set()
	for api, digest in SNAPSHOTS.items():
		data = (directory / f"pms{api}.html").read_bytes()
		if hashlib.sha256(data).hexdigest() != digest:
			raise ValueError(f"PMS {api} source changed. Review the new edition before remapping lines.")
		scan = Source(api)
		html = data.decode()
		scan.feed(html)
		pms_passages.verify(api, html, passages, show)
		details = pms_details.verify_source(api, html, cells, conditions, prose)
		checked = pms_details.verify_steps(details, html, steps)
		print(f"PMS {api}    {checked} algorithm instructions and variable descriptions")
		pms_details.verify_notes(api, html, notes)
		count = pms_variables.reconcile(api, html, QUEUE.with_name("pms-variables.jsonl"))
		print(f"PMS {api}    {count} required phase variables across 16 scopes")
		scan.close()
		delta = scan.captions ^ headings[api]
		if delta:
			raise ValueError(f"PMS {api} unmapped or invalid captions {sorted(delta)}")
		totals = collections.Counter(kind for kind, _ in scan.captions)
		print(f"PMS {api}    {len(scan.keys)} references    {dict(sorted(totals.items()))}")
		keys.update(scan.keys)
	return keys


def reconcile(prior, queue):
	validate(queue)
	keys = set()
	cases = set()
	counts = collections.Counter()
	for row in [*prior, *queue]:
		key = tuple(row[k] for k in KEY)
		if key in keys or key[0] not in EAPIS or key[-1] not in ("must", "shall", "should"):
			raise ValueError(f"duplicate or invalid source {key}")
		keys.add(key)
		if "Status" in row:
			if row["Status"] != "checked":
				raise ValueError(f"review still open for {key}")
			scope, evidence = "manager", row["Case"]
		else:
			scope, evidence = row["Scope"], row["Evidence"]
		if not evidence.strip():
			raise ValueError(f"missing evidence for {key}")
		counts[scope] += 1
		if scope in EXCLUSIONS:
			continue
		if scope not in ("manager", "guest"):
			raise ValueError(f"unknown scope for {key}")
		guest = False
		for case in evidence.split():
			if case in (f"TestPMSGuestLabels/{key[0]}", f"TestPMSGuestOwnership/{key[0]}"):
				guest = True
				continue
			if case not in PACKAGES or any(api != key[0] and api in case.split("/") for api in EAPIS):
				raise ValueError(f"invalid PMS case {case} for {key}")
			cases.update((package, case) for package in PACKAGES[case])
		if guest != (scope == "guest"):
			raise ValueError(f"guest scope mismatch for {key}")
	# Prevent silently reclassifying a manager obligation as an exclusion.
	identity = sorted("/".join([*(row[k] for k in KEY), row["Scope"]]) for row in prior)
	if hashlib.sha256("\n".join(identity).encode()).hexdigest() != PRIOR_HASH:
		raise ValueError("source inventory or scope differs from the prior review")
	return keys, cases, counts


def results(stream, required, index=None):
	index = index or {}
	required = required | {case for case, _, _ in index.values()}
	seen = {}
	passed = collections.Counter()
	for line in stream:
		if line.startswith("bash -n "):
			continue
		event = json.loads(line)
		case = event.get("Package", "").removeprefix("github.com/airencracken/arise/"), event.get("Test")
		if event["Action"] == "output" and "PMS_TABLE " in event.get("Output", ""):
			match = re.fullmatch(r"\s*[\w.]+_test\.go:\d+: PMS_TABLE (.+)\n?", event["Output"])
			if not match:
				raise ValueError(f"malformed table output for {case}")
			pms_details.record_observation(index, seen, case, json.loads(match[1]))
		if event["Action"] == "fail" or (event["Action"] == "skip" and case in required):
			raise ValueError(f"failed or skipped {case}")
		if event["Action"] == "pass" and case in required:
			passed[case] += 1
	missing = [case for case in required if passed[case] != 1]
	if missing:
		raise ValueError(f"missing or repeated passes for {len(missing)} cases including {sorted(missing)[0]}")

	if absent := index.keys() - seen.keys():
		raise ValueError(f"missing {len(absent)} observations including {min(absent)}")
	return [seen[key] for key in sorted(seen)]


def guest_record(lines, name):
	start = "=== RUN   " + name
	passes = [i for i, line in enumerate(lines) if line.startswith(f"--- PASS: {name} (")]
	if lines.count(start) != 1 or len(passes) != 1 or lines.index(start) + 1 >= passes[0]:
		raise ValueError(f"missing or repeated {name}")
	return lines[lines.index(start) + 1]


def userpriv_results(text):
	"""Check both credentials recorded by the guest test for every EAPI."""
	lines = [line.strip() for line in text.splitlines()]
	if lines.count("PASS") != 1 or any(line.startswith(("--- FAIL:", "--- SKIP:", "FAIL")) for line in lines):
		raise ValueError("expected one successful privilege probe")
	for api in EAPIS:
		for mode in ("ordinary", "restricted"):
			name = f"TestPMSGuestUserpriv/{api}/{mode}"
			match = re.fullmatch(r"userpriv_guest_test.go:\d+: src_unpack UID and EUID (\d+)", guest_record(lines, name))
			if not match or (int(match[1]) == 0) != (mode == "restricted"):
				raise ValueError(f"unexpected credentials for {name}")
		for phase in pms_details.PHASE_ACCESS.values():
			name = f"TestPMSGuestPhaseAccess/{api}/{phase}"
			count = 2 if phase in ("pkg_setup", "pkg_preinst") else 1
			pattern = rf"userpriv_guest_test.go:\d+: {phase} UID and EUID 0, {count} protected files updated"
			if not re.fullmatch(pattern, guest_record(lines, name)):
				raise ValueError(f"unexpected access for {name}")


def main():
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("--spec-dir", type=Path, help="directory holding pms7.html, pms8.html, pms9.html")
	parser.add_argument("--show-open", metavar="SECTION",
		help="print open passages in a chapter, section (e.g. 12.3.9) or all, using --spec-dir")
	parser.add_argument("--require-reviewed-prose", action="store_true",
		help="fail if any prose passages are still open, requires --spec-dir")
	parser.add_argument("--all-tracks", action="store_true", help="require all three manifests, --userpriv-log and --guest-log")
	parser.add_argument("--events", type=Path, help="full go test -json run")
	parser.add_argument("--userpriv-log", type=Path, help="verbose userpriv and phase access tests from a disposable guest")
	parser.add_argument("--guest-log", type=Path, help="verbose ownership and label tests with enforcement status")
	parser.add_argument("--observations", type=Path, help="export verified table values as JSON Lines")
	args = parser.parse_args()
	if (args.show_open or args.require_reviewed_prose) and not args.spec_dir:
		parser.error("--show-open and --require-reviewed-prose require --spec-dir")
	if (args.observations or args.all_tracks) and not args.events:
		parser.error("--observations and --all-tracks require --events")
	if args.all_tracks and not args.userpriv_log:
		parser.error("--all-tracks requires --userpriv-log for RESTRICT=userpriv")
	if args.all_tracks and not args.guest_log:
		parser.error("--all-tracks requires --guest-log for ownership and SELinux labels")
	with PRIOR.open(encoding="utf-8", newline="") as stream:
		prior = list(csv.DictReader(stream, delimiter="\t"))
	keys, cases, counts = reconcile(prior, read_queue())
	if len(keys) != 1056:
		raise ValueError("expected 1,056 frozen references")
	with QUEUE.with_name("pms-structures.tsv").open(encoding="utf-8", newline="") as stream:
		headings, related = structures(csv.DictReader(stream, delimiter="\t"))
	with QUEUE.with_name("pms-cells.tsv").open(encoding="utf-8", newline="") as stream:
		cells = list(csv.DictReader(stream, delimiter="\t"))
	with QUEUE.with_name("pms-conditions.tsv").open(encoding="utf-8", newline="") as stream:
		conditions = list(csv.DictReader(stream, delimiter="\t"))
	with QUEUE.with_name("pms-assertions.tsv").open(encoding="utf-8", newline="") as stream:
		index = pms_details.assertion_index(cells, csv.DictReader(stream, delimiter="\t"), PACKAGES)
	with QUEUE.with_name("pms-footnotes.tsv").open(encoding="utf-8", newline="") as stream:
		notes = list(csv.DictReader(stream, delimiter="\t"))
	if collections.Counter(row["EAPI"] for row in notes) != {"7": 5, "8": 5, "9": 7}:
		raise ValueError("unexpected footnote inventory")
	with QUEUE.with_name("pms-prose.tsv").open(encoding="utf-8", newline="") as stream:
		prose = list(csv.DictReader(stream, delimiter="\t"))
	if collections.Counter(row["EAPI"] for row in prose) != {"7": 31, "8": 32, "9": 34}:
		raise ValueError("unexpected prose inventory")
	rows = conditions + notes + prose
	reviewed = pms_details.review_cases(rows, PACKAGES)
	if pms_details.review_fingerprint(rows) != REVIEW_HASH:
		raise ValueError("review changed source locations, scopes or test assignments")
	steps_file = QUEUE.with_name("pms-steps.tsv")
	if hashlib.sha256(steps_file.read_bytes()).hexdigest() != STEPS_HASH:
		raise ValueError("algorithm or description assignments changed")
	with steps_file.open(encoding="utf-8", newline="") as stream:
		steps = list(csv.DictReader(stream, delimiter="\t"))
	related.update(pms_details.review_cases(steps, PACKAGES))
	related.update(reviewed)
	path = QUEUE.with_name("pms-passages.tsv")
	if hashlib.sha256(path.read_bytes()).hexdigest() != PASSAGES_HASH:
		raise ValueError("passage inventory or review decisions changed")
	passages, bindings = pms_passages.load(path, PACKAGES, complete=args.require_reviewed_prose)
	if args.show_open is not None and not any(pms_passages.in_section(row["Section"], args.show_open) for row in passages):
		parser.error(f"unknown PMS chapter or section {args.show_open!r}")
	related.update(bindings)
	pending = sum(row["Scope"] == "Open" for row in passages)
	print(f"{len(passages)} prose passages, {len(passages)-pending} reviewed, {pending} open, {len(bindings)} distinct cases cited")
	families = case_families()
	related.update(pms_details.verify_inventory(cells, conditions, headings, families))
	for api, expected in (("7", (194, 102, 13)), ("8", (223, 102, 15)), ("9", (233, 113, 19))):
		counts_for_api = tuple(sum(row["EAPI"] == api for row in rows) for rows in (cells, conditions))
		direct = sum(row["EAPI"] == api and "TableCapabilities" in row["Evidence"].split() for row in cells)
		if (*counts_for_api, direct) != expected:
			raise ValueError(f"missing table evidence or unexpected inventory for PMS {api}")
	scopes = collections.Counter(row["Scope"] for row in conditions)
	if scopes != {"Manager": 260, "Guest": 6, "Author": 29, "Context": 22}:
		raise ValueError(f"review changed condition scopes {scopes}")
	print(f"{len(cells)} table values, {len(conditions)} qualifiers and {len(notes)} footnotes across PMS 7, 8 and 9")
	print(f"Reviews including {len(prose)} prose markers require {len(reviewed)} distinct host cases plus guest ownership checks.")
	if args.spec_dir:
		delta = sources(args.spec_dir, headings, cells, conditions, notes, prose, steps, passages, args.show_open) ^ keys
		if delta:
			raise ValueError(f"{len(delta)} unmatched source locations including {sorted(delta)[0]}")
	print(f"{len(keys)} references    {dict(counts)}")
	if args.events:
		with args.events.open(encoding="utf-8") as stream:
			if args.all_tracks:
				pms_evidence.select(stream, pms_evidence.required_cases())
				stream.seek(0)
				for track, packages in CHECKS.items():
					print(f"{track}    {sum(map(len, packages.values()))} required cases passed")
			observations = results(stream, cases | related, index)
		kinds = collections.Counter(row["kind"] for row in observations)
		print(f"Verified {len(observations)} table comparisons    {dict(kinds)}")
		print(f"Verified {len(cases)} cited cases and {len(related)} related cases ({len(cases | related)} distinct).")
	if args.userpriv_log:
		userpriv_results(args.userpriv_log.read_text(encoding="utf-8"))
		print("Verified six conditional userpriv and 18 privileged phase probes.")
	else:
		print("Userpriv guest evidence was not checked.")
	if args.guest_log:
		guest_results(args.guest_log.read_text(encoding="utf-8"))
		print("Verified six guest ownership and label cases in the supplied log.")
	else:
		print("Guest evidence was not checked.")
	if args.observations:
		with args.observations.open("x", encoding="utf-8") as out:
			for row in observations:
				print(json.dumps(row, ensure_ascii=False), file=out)
	if pending:
		print(f"Prose review incomplete. {pending} passages still open.")
	else:
		print("Prose review complete for the recorded inventory.")


if __name__ == "__main__":
	try:
		main()
	except (ValueError, OSError) as error:
		raise SystemExit(str(error))
