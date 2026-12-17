"""Extract edition-specific data cells and prose qualifiers from frozen PMS HTML."""
from collections import Counter
from html.parser import HTMLParser
import re

QUALIFIER = re.compile(r"\b(?:except|exceptions?|unless|excluding|otherwise|however)\b", re.I)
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
		self.branches = []
		self.lines = Counter()

	def handle_starttag(self, tag, attrs):
		attr = dict(attrs)
		if attr.get("class") == "appendixHead":
			self.done = True
		if match := SECTION.fullmatch(attr.get("id", "")):
			self.section = match[1]
		if tag == "span" and attr.get("class") == "id":
			self.caption = True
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


def verify_source(api, html, cells, conditions):
	source = Details(api)
	source.feed(html)
	source.close()
	for title, extracted, columns, rows in (
			("cell", source.cells(), CELL, cells),
			("condition", source.branches, BRANCH, conditions)):
		expected = Counter(tuple(row[key] for key in columns) for row in rows if row["EAPI"] == api)
		actual = Counter(extracted)
		if expected != actual:
			diff = (expected - actual) or (actual - expected)
			raise ValueError(f"PMS {api} {title} mismatch at {next(iter(diff))}")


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
