import hashlib
import json
import unittest

from compare_use_dependencies import CORPUS, decision, replay


class UseDependencyComparison(unittest.TestCase):
	def test_corpus_and_command_controls(self):
		raw = CORPUS.read_bytes()
		report = json.loads(CORPUS.with_name("pms-use-dep-results.json").read_bytes())
		self.assertEqual(report["corpus_sha256"], hashlib.sha256(raw).hexdigest())
		self.assertEqual(len(report["rows"]), 378)
		seen = set()
		for line, row in zip(raw.splitlines(), report["rows"], strict=True):
			case = json.loads(line)
			self.assertEqual(case, {key: row[key] for key in case})
			key = tuple(case[k] for k in ("eapi", "atom", "caller", "provider"))
			self.assertNotIn(key, seen)
			seen.add(key)
			for tool, command in (("portage", "emerge"), ("pkgcore", "pmerge")):
				self.assertIsInstance(row[tool], bool)
				self.assertEqual(command in row, replay(row))
				if replay(row):
					self.assertIs(row[command], row[tool])
		for api in "789":
			rows = [r for r in report["rows"] if r["eapi"] == api]
			self.assertEqual(len(rows), 126)
			self.assertEqual(sum(r["want"] != r["portage"] for r in rows), 2)
			self.assertEqual(sum(r["want"] != r["pkgcore"] for r in rows), 6)
			self.assertEqual(sum(map(replay, rows)), 10)

	def test_command_failures_are_not_rejections(self):
		for tool in ("emerge", "pmerge"):
			for status, output in [(0, "cat/probe-1::gentoo"), (1, "cat/probe-1 internal error"),
					(2, "resolution failed cat/probe-1 request cat/pkg[x]")]:
				with self.assertRaises(ValueError):
					decision(tool, status, output)
			self.assertTrue(decision(tool, 0, "cat/probe-1::gentoo cat/pkg-1::gentoo 2 packages"))
		self.assertFalse(decision("emerge", 1, "cat/probe-1 cat/pkg-1 Missing IUSE: x"))
		self.assertFalse(decision("pmerge", 1, "resolution failed cat/probe-1 request cat/pkg[x]"))
