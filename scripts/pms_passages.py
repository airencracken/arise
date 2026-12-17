"""Locate PMS prose independently of keywords. Never publish the source text."""
import csv
from dataclasses import dataclass
import hashlib
from html.parser import HTMLParser

import pms_details

FIELDS = ("EAPI", "Section", "Line", "SHA256", "Scope", "Review", "Cases")
BLOCK = {"p", "li", "dt", "dd", "div", "blockquote", "ul", "ol", "dl"}
HEADINGS = {"h1", "h2", "h3", "h4", "h5", "h6"}


@dataclass(frozen=True)
class Passage:
	api: str
	section: str
	line: int
	text: str

	def location(self):
		digest = hashlib.sha256(self.text.encode()).hexdigest()
		return self.api, self.section, str(self.line), digest


class Reader(HTMLParser):
	"""Keep inline text together. Lists can be nested inside definitions."""
	def __init__(self, api):
		super().__init__()
		self.api = api
		self.section = None
		self.done = False
		self.ignored = []
		self.parts = []
		self.entries = []

	def flush(self):
		if self.parts:
			text = " ".join("".join(self.parts).split())
			if text:
				self.entries.append(Passage(self.api, self.section, self.line, text))
			self.parts.clear()

	def handle_starttag(self, tag, attrs):
		attr = dict(attrs)
		if self.done:
			return
		if attr.get("class") == "appendixHead":
			self.flush()
			self.done = True
			return
		if match := pms_details.SECTION.fullmatch(attr.get("id") or ""):
			self.flush()
			self.section = match[1]
		if tag in BLOCK or tag in HEADINGS or tag in ("pre", "table"):
			self.flush()
		if tag in HEADINGS or tag in ("pre", "table", "style", "script") or (
				tag == "div" and (attr.get("class") == "float" or "div" in self.ignored)):
			self.ignored.append(tag)
		if tag == "br":
			self.handle_data(" ")
		if tag == "img":
			self.handle_data(attr.get("alt", ""))

	def handle_endtag(self, tag):
		if tag in BLOCK or tag in HEADINGS:
			self.flush()
		if self.ignored and self.ignored[-1] == tag:
			self.ignored.pop()

	def handle_data(self, data):
		if not self.section or self.done or self.ignored:
			return
		if not self.parts:
			if not data.strip():
				return
			self.line = self.getpos()[0] + data[:len(data)-len(data.lstrip())].count("\n")
		self.parts.append(data)


def extract(api, html):
	reader = Reader(api)
	reader.feed(html)
	reader.close()
	reader.flush()
	return reader.entries


def load(path, packages, complete=False):
	"""Validate review decisions independently of the source extraction."""
	with path.open(encoding="utf-8", newline="") as stream:
		reader = csv.DictReader(stream, delimiter="\t")
		if tuple(reader.fieldnames or ()) != FIELDS:
			raise ValueError("wrong passage columns")
		rows = list(reader)
	if not rows:
		raise ValueError("empty passage review")
	for row in rows:
		if None in row or not all(row.values()) or row["EAPI"] not in ("7", "8", "9"):
			raise ValueError(f"incomplete passage {row}")
		if row["Scope"] == "Open":
			if row["Cases"] != "-" or row["Review"] != "-":
				raise ValueError(f"unreviewed passage with evidence {row}")
		elif row["Review"].strip() == "-":
			raise ValueError(f"missing disposition {row}")
	reviewed = [row for row in rows if row["Scope"] != "Open"]
	if complete and len(reviewed) != len(rows):
		raise ValueError(f"{len(rows)-len(reviewed)} passages still open")
	return rows, pms_details.review_cases(reviewed, packages)


def in_section(section, show):
	return show == "all" or section == show or section.startswith(show + ".")


def verify(api, html, rows, show=None):
	expected = [tuple(row[k] for k in FIELDS[:4]) for row in rows if row["EAPI"] == api]
	entries = extract(api, html)
	if not entries or [item.location() for item in entries] != expected:
		raise ValueError(f"PMS {api} passage locations or contents changed")
	if show:
		for item, row in zip(entries, (r for r in rows if r["EAPI"] == api), strict=True):
			if row["Scope"] == "Open" and in_section(item.section, show):
				print(f"PMS {api} {item.section} line {item.line}  {item.text}")
