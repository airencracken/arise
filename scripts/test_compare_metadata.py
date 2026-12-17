import hashlib
import json
import unittest

from compare_metadata import CORPUS, differences


class MetadataTests(unittest.TestCase):
	def test_chapter_seven_inputs(self):
		rows = [json.loads(line) for line in CORPUS.read_text(encoding="utf-8").splitlines()]
		self.assertCountEqual([(r["eapi"], r["name"]) for r in rows],
			[(api, name) for api in "789" for name in ("unset", "empty", "explicit")])
		for case in rows:
			self.assertEqual(case["want"]["EAPI"], case["eapi"])
			self.assertEqual(set(case["eclasses"]), {"inner", "outer"})
			self.assertIn("inherit outer", case["ebuild"])

	def test_recorded_comparison_matches_inputs(self):
		raw = CORPUS.read_bytes()
		report = json.loads(CORPUS.with_name("pms-metadata-results.json").read_bytes())
		self.assertEqual(report["corpus_sha256"], hashlib.sha256(raw).hexdigest())
		for line, row in zip(raw.splitlines(), report["rows"], strict=True):
			case = json.loads(line)
			self.assertEqual((case["name"], case["eapi"]), (row["name"], row["eapi"]))
			for manager in ("pkgcore", "portage"):
				self.assertTrue(report[manager])
				self.assertEqual(differences(case["want"], row[manager]), {})

	def test_only_unordered_metadata_can_move(self):
		want = dict(INHERITED="outer inner", DEFINED_PHASES="setup compile", IUSE="+ssl test",
			HOMEPAGE="https://a https://b", RDEPEND="")
		data = dict(INHERITED="inner outer", DEFINED_PHASES="compile setup", IUSE="test +ssl",
			HOMEPAGE="https://b https://a")
		self.assertEqual(differences(want, data), {"HOMEPAGE": data["HOMEPAGE"]})
		self.assertEqual(differences({"INHERITED": "outer inner"}, {"INHERITED": "outer"}), {"INHERITED": "outer"})
		self.assertEqual(differences({"DEFINED_PHASES": "-"}, {}), {"DEFINED_PHASES": ""})
