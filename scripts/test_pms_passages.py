"""Regression tests for the prose inventory and its release check."""
import contextlib
import csv
import io
from pathlib import Path
import tempfile
import unittest

import pms_passages as passages


HTML = """<p>Introduction</p>
<h2 id="x1-10002">First heading</h2>
<p>Read <span>the</span>
  <b>value</b> &amp; compare.</p>
<div class="float"><div>Algorithm</div>Caption</div>
<pre>example</pre><table><tr><td>Table value</td></tr></table>
<h3 id="x1-20002.1">Second heading</h3>
<dl><dt>Item</dt><dd>Before<ul><li>Inner</li></ul>After</dd></dl>
<h2 class="appendixHead">Appendix</h2><p>Ignored</p>"""
PACKAGES = {"TestValue/9": {"internal/a", "internal/b"}, "TestValue/7": {"internal/a"}}


class PassageTests(unittest.TestCase):
	def setUp(self):
		self.entries = passages.extract("9", HTML)
		self.rows = [(*e.location(), "Open", "-", "-") for e in self.entries]

	def load(self, complete=False):
		with tempfile.TemporaryDirectory() as directory:
			path = Path(directory) / "passages.tsv"
			with path.open("w", newline="", encoding="utf-8") as out:
				writer = csv.writer(out, delimiter="\t")
				writer.writerow(passages.FIELDS)
				writer.writerows(self.rows)
			return passages.load(path, PACKAGES, complete=complete)

	def test_extraction(self):
		self.assertEqual([(e.section, e.line, e.text) for e in self.entries], [
			("2", 3, "Read the value & compare."), ("2.1", 8, "Item"),
			("2.1", 8, "Before"), ("2.1", 8, "Inner"), ("2.1", 8, "After")])

	def test_source_identity(self):
		rows, _ = self.load()
		passages.verify("9", HTML, rows)
		for html, cases in (
				(HTML.replace("value", "new value"), rows), ("\n" + HTML, rows),
				(HTML, rows[:-1]), (HTML, rows + rows[:1]), (HTML, rows[::-1])):
			with self.assertRaisesRegex(ValueError, "locations or contents changed"):
				passages.verify("9", html, cases)

	def test_review(self):
		self.rows[0] = (*self.entries[0].location(), "Manager", "Compare the value.", "TestValue/9")
		with self.assertRaisesRegex(ValueError, "4 passages still open"):
			self.load(complete=True)
		rows, cases = self.load()
		self.assertEqual(cases, {("internal/a", "TestValue/9"), ("internal/b", "TestValue/9")})
		output = io.StringIO()
		with contextlib.redirect_stdout(output):
			passages.verify("9", HTML, rows, show="3")
			self.assertFalse(output.getvalue())
			passages.verify("9", HTML, rows, show="2")
		self.assertEqual(output.getvalue().splitlines(),
			[f"PMS 9 2.1 line 8  {name}" for name in ("Item", "Before", "Inner", "After")])
		self.rows[1:] = [(*e.location(), "Context", "Examples.", "-") for e in self.entries[1:]]
		reviewed, complete = self.load(complete=True)
		self.assertEqual(complete, cases)
		passages.verify("9", HTML, reviewed)

	def test_malformed_reviews(self):
		for decision in (
				("Manager", "Check", "TestMissing"), ("Manager", "Check", "TestValue/7"),
				("Open", "-", "TestValue/9"), ("Open", "Stale", "-"),
				("Author", " ", "-"), ("Context", "-", "-"), ("Claimed", "Check", "-"),
				("Manager", "Check", "TestValue/9 TestValue/9"), ("Manager", "Check")):
			self.rows[0] = (*self.entries[0].location(), *decision)
			with self.subTest(decision=decision), self.assertRaises(ValueError):
				self.load()

	def test_show_open_section(self):
		html = HTML.replace('<h2 class="appendixHead">',
			'<h4 id="x1-30002.1.3">Child</h4><p>Nested</p>'
			'<h3 id="x1-40002.10">Sibling</h3><p>Sibling text</p><h2 class="appendixHead">')
		self.rows = [(*e.location(), "Open", "-", "-") for e in passages.extract("9", html)]
		self.rows[1] = (*self.rows[1][:4], "Context", "Reviewed heading", "-")
		rows, _ = self.load()
		with contextlib.redirect_stdout(io.StringIO()) as output:
			passages.verify("9", html, rows, "2.1")
		self.assertIn("Inner", output.getvalue())
		self.assertIn("Nested", output.getvalue())
		for text in ("Item", "Sibling text", "Read the value"):
			self.assertNotIn(text, output.getvalue())
