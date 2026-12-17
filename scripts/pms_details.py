"""Extract edition-specific data cells and prose qualifiers from frozen PMS HTML."""
from collections import Counter
import hashlib
from html.parser import HTMLParser
import re

QUALIFIER = re.compile(r"\b(?:except|exceptions?|unless|excluding|otherwise|however)\b", re.I)
GUARANTEE = re.compile(r"\b(?:always|never|guarantee[sd]?|forbidden|prohibited|is\s+an\s+error)\b", re.I)
SECTION = re.compile(r"x1-\d+000((?:[2-9]|1[0-4])(?:\.\d+)*)")
CELL = ("EAPI", "Table", "Row", "Column", "Value")
BRANCH = ("EAPI", "Section", "Line", "Occurrence", "Word")


class Details(HTMLParser):
	def __init__(self, api):
		super().__init__()
		self.api = api
		self.section = None
		self.done = False
		self.caption = False
		self.table = self.row = self.cell = None
		self.tables = {}
		self.table_depth = 0
		self.branches = []
		self.prose = []
		self.prose_lines = Counter()
		self.lines = Counter()

	def handle_starttag(self, tag, attrs):
		attr = dict(attrs)
		if attr.get("class") == "appendixHead":
			self.done = True
		if match := SECTION.fullmatch(attr.get("id", "")):
			self.section = match[1]
		if tag == "span" and attr.get("class") == "id":
			self.caption = True
		if tag == "table":
			self.table_depth += 1
		if tag == "tr" and self.table is not None:
			self.row = []
		if tag in ("td", "th") and self.row is not None:
			self.cell = ""

	def handle_data(self, data):
		if self.done or self.section is None:
			return
		if self.caption:
			self.caption = False
			if match := re.match(r"Table\s+(\d+\.\d+)", data):
				self.table = match[1]
				if self.table in self.tables:
					raise ValueError(f"duplicate table {self.table}")
				self.tables[self.table] = []
		if self.cell is not None:
			self.cell += data
		if self.table is None and not self.table_depth:
			for match in GUARANTEE.finditer(data):
				number = self.getpos()[0] + data.count("\n", 0, match.start())
				self.prose_lines[number] += 1
				word = " ".join(match[0].lower().split())
				self.prose.append((self.api, self.section, str(number), str(self.prose_lines[number]), word))
		for offset, line in enumerate(data.splitlines()):
			for word in QUALIFIER.findall(line):
				number = self.getpos()[0] + offset
				self.lines[number] += 1
				self.branches.append((self.api, self.section, str(number), str(self.lines[number]), word.lower()))

	def handle_endtag(self, tag):
		if tag in ("td", "th") and self.cell is not None:
			self.row.append(" ".join(self.cell.split()))
			self.cell = None
		if tag == "tr" and self.row is not None:
			if any(self.row):
				self.tables[self.table].append(self.row)
			self.row = None
		if tag == "table":
			self.table_depth -= 1
			self.table = None

	def cells(self):
		for number, rows in self.tables.items():
			if not rows:
				raise ValueError(f"empty table {number}")
			if rows[0][0] == "EAPI":
				yield from self.selected(number, rows)
				continue
			# The phase-variable table also has a prose description column.
			# Scope and consistency are tabular. Keep descriptions out of the count.
			headers = rows[0]
			for row in rows[1:]:
				if not row[0] or len(row) != len(headers):
					raise ValueError(f"invalid row in {number}: {row}")
				for header, value in zip(headers[1:], row[1:]):
					if header != "Description":
						yield self.api, number, row[0], header, value

	def selected(self, number, rows):
		# Banned commands and econf can have two panels with independent
		# selectors. Some headings span a second row of individual commands.
		found = None
		for row in rows:
			if row[0] == "EAPI":
				if found is False:
					raise ValueError(f"missing EAPI {self.api} in {number}")
				headings, found = row[1:], False
				continue
			if not row[0]:
				headings = row[1:]
				continue
			if len(row) != len(headings) + 1 or not re.fullmatch(r"\d+(?:, \d+)*", row[0]):
				raise ValueError(f"invalid EAPI row in {number}: {row}")
			if self.api not in row[0].split(", "):
				continue
			if found:
				raise ValueError(f"ambiguous EAPI {self.api} in {number}")
			found = True
			for heading, value in zip(headings, row[1:]):
				if not heading and not value:
					continue
				if not heading or not value:
					raise ValueError(f"incomplete cell in {number}")
				yield self.api, number, "EAPI", heading, value
		if not found:
			raise ValueError(f"missing EAPI {self.api} in {number}")


def verify_source(api, html, cells, conditions, prose=()):
	source = Details(api)
	source.feed(html)
	source.close()
	for title, extracted, columns, rows in (
			("cell", source.cells(), CELL, cells),
			("condition", source.branches, BRANCH, conditions),
			("prose", source.prose, BRANCH, prose)):
		expected = Counter(tuple(row[key] for key in columns) for row in rows if row["EAPI"] == api)
		actual = Counter(extracted)
		if expected != actual:
			diff = (expected - actual) or (actual - expected)
			raise ValueError(f"PMS {api} {title} mismatch at {next(iter(diff))}")
	return source


def verify_inventory(cells, conditions, headings, families):
	"""Require related evidence from the same edition or a shared case."""
	tests = set()
	seen = set()
	tables = set()
	for row in cells + conditions:
		api = row["EAPI"]
		is_cell = "Table" in row
		key = tuple(row[k] for k in (CELL[:-1] if is_cell else BRANCH[:-1]))
		if api not in headings or key in seen or not all(key) or None in row:
			raise ValueError(f"invalid or repeated detail {key}")
		seen.add(key)
		if is_cell:
			if not row["Value"]:
				raise ValueError(f"empty cell {key}")
			tables.add((api, row["Table"]))
		else:
			if not row["Condition"] or not QUALIFIER.fullmatch(row["Word"]):
				raise ValueError(f"invalid condition {key}")
			if row["Scope"] != "Manager":
				special = {("Guest", "Ownership"), ("Author", "Ebuild"), ("Context", "Introduction"),
					("Context", "Naming"), ("Context", "Alternative"), ("Context", "Legacy")}
				if (row["Scope"], row["Evidence"]) not in special:
					raise ValueError(f"unrecognized condition scope {key}")
				continue
		names = row["Evidence"].split()
		if not names or len(names) != len(set(names)):
			raise ValueError(f"invalid evidence for {key}")
		for name in names:
			evidence = families.get((api, name))
			if not evidence:
				raise ValueError(f"no evidence for {key} in {name}")
			tests.update(evidence)
	expected = {(api, n) for api, items in headings.items() for kind, n in items if kind == "Table"}
	if tables != expected:
		raise ValueError(f"unmapped tables {sorted(tables ^ expected)}")
	return tests


def assertion_index(cells, assertions, packages):
	"""Bind each edition-specific key to one required test and interpretation."""
	expected = {tuple(row[k] for k in CELL[:-1]): row["Value"] for row in cells}
	index = {}
	for row in assertions:
		key = tuple(row[k] for k in CELL[:-1])
		kind, package, test = row["Kind"], row["Package"], row["Test"]
		if key not in expected or key in index or None in row:
			raise ValueError(f"unknown or repeated assertion {key}")
		if kind not in ("observed", "permission", "inactive"):
			raise ValueError(f"invalid interpretation for {key}")
		if package not in packages.get(test, ()) or test.split("/")[1:2] != [key[0]]:
			raise ValueError(f"invalid test for {key}: {package} {test}")
		index[key] = ((package, test), expected[key], kind)
	if missing := expected.keys() - index.keys():
		raise ValueError(f"missing assertion for {min(missing)}")
	return index


def record_observation(index, seen, case, data):
	fields = ("eapi", "table", "row", "column", "value", "kind")
	if not isinstance(data, dict) or data.keys() != set(fields) or not all(isinstance(v, str) for v in data.values()):
		raise ValueError(f"invalid observation from {case}")
	key = tuple(data[k] for k in fields[:4])
	if key in seen or index.get(key) != (case, data["value"], data["kind"]):
		raise ValueError(f"repeated or mismatched observation for {key} from {case}")
	seen[key] = data


def review_fingerprint(rows):
	"""Bind the reviewed scope and concrete test list to each source location."""
	keys = ("EAPI", "Section", "Line", "Occurrence", "Word", "Anchor", "Scope", "Cases")
	assignments = sorted("\t".join(row.get(k) or "" for k in keys) for row in rows)
	return hashlib.sha256("\n".join(assignments).encode()).hexdigest()


PHASE_ACCESS = {
	"9.1.3": "pkg_setup", "9.1.10": "pkg_preinst", "9.1.11": "pkg_postinst",
	"9.1.12": "pkg_prerm", "9.1.13": "pkg_postrm", "9.1.14": "pkg_config",
}


def review_cases(rows, packages):
	"""Resolve the exact required cases for conditional wording and notes."""
	tests = set()
	for row in rows:
		api, scope = row["EAPI"], row["Scope"]
		names = (row.get("Cases") or "").split()
		if api not in ("7", "8", "9") or not (row.get("Review") or "").strip() or None in row:
			raise ValueError(f"incomplete review {row}")
		if scope in ("Context", "Author"):
			if names != ["-"]:
				raise ValueError(f"unexpected test for {scope} review {row}")
			continue
		if scope == "PhaseAccess":
			phase = PHASE_ACCESS.get(row.get("Section"))
			if not phase or names != [f"TestPMSGuestPhaseAccess/{api}/{phase}"]:
				raise ValueError(f"invalid phase access review {row}")
			continue
		if scope == "Userpriv":
			section = "8.2.8" if api == "7" else "7.3.6"
			if row.get("Section") != section or names != [
					f"TestPMSGuestUserpriv/{api}/{mode}" for mode in ("ordinary", "restricted")]:
				raise ValueError(f"invalid userpriv review {row}")
			continue
		if scope in ("Guest", "Labels"):
			probe = "Ownership" if scope == "Guest" else "Labels"
			if row.get("Section") not in ("13.2.1", "13.3.1") or names != [f"TestPMSGuest{probe}/{api}"]:
				raise ValueError(f"invalid merge guest review {row}")
			continue
		if scope != "Manager" or not names or len(names) != len(set(names)):
			raise ValueError(f"missing or repeated evidence {row}")
		for name in names:
			edition = re.search(r"/(?:EAPI-)?([0-9]+)(?:/|$)", name)
			if not packages.get(name) or edition and edition[1] != api:
				raise ValueError(f"invalid test {name} for EAPI {api}")
			tests.update((package, name) for package in packages[name])
	return tests


def verify_notes(api, html, notes):
	"""Match all note targets to their citations, including repeated calls."""
	want = Counter(r["Anchor"] for r in notes if r["EAPI"] == api)
	targets = Counter(re.findall(r"""\bid=['"](fn\d+x\d+)['"]""", html))
	citations = set(re.findall(r"""\bhref=['"]#(fn\d+x\d+)['"]""", html))
	if targets != want or set(want) != citations or any(n != 1 for n in want.values()):
		raise ValueError(f"missing, duplicated or unreferenced footnote in PMS {api}")


def step_keys(rows):
	"""Expand the reviewed ranges to one key per instruction or description."""
	for row in rows:
		kind, item, span = row["Kind"], row["Item"], row["Steps"]
		if kind == "Description":
			yield kind, item, span
			continue
		if kind != "Algorithm" or not re.fullmatch(r"[1-9]\d*-[1-9]\d*", span):
			raise ValueError(f"invalid algorithm range {row}")
		start, end = map(int, span.split("-"))
		if not start <= end <= 1000:
			raise ValueError(f"out-of-range instruction {row}")
		for number in range(start, end + 1):
			yield kind, item, str(number)


def verify_steps(source, html, rows):
	"""Check each numbered algorithm instruction and each description once."""
	keys = []
	current = None
	for caption, line in re.findall(
			r"""Algorithm\s+([0-9]+\.[0-9]+):|<span class=['"]ALCitem['"]>([0-9]+):</span>""", html):
		if caption:
			current = caption
		else:
			keys.append(("Algorithm", current, line))
	for table, cells in source.tables.items():
		if "Description" in cells[0]:
			index = cells[0].index("Description")
			for row in cells[1:]:
				if not row[index]:
					raise ValueError(f"missing description for {row[0]}")
				keys.append(("Description", table, row[0]))
	mapped = list(step_keys(row for row in rows if row["EAPI"] == source.api))
	if len(keys) != len(set(keys)) or Counter(keys) != Counter(mapped):
		diff = set(keys) ^ set(mapped)
		raise ValueError(f"PMS {source.api} repeated or unmapped steps {sorted(diff)[:3]}")
	return len(keys)
