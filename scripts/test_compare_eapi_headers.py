import json
from pathlib import Path
import unittest

from check_compatibility import CHECKS, worker_cases
from compare_eapi_headers import compare


class HeaderObservations(unittest.TestCase):
	def setUp(self):
		path = Path(__file__).resolve().parents[1] / "docs/compatibility/eapi-headers.json"
		self.rows = json.loads(path.read_text())["rows"]
		self.cases = [dict(id=i, op="eapi-header", eapi=r["eapi"], args=[r["source"]], want=r["arise"])
			for i, r in enumerate(self.rows)]
		self.portage = [dict(id=i, got=r["portage"]) for i, r in enumerate(self.rows)]
		self.pkgcore = [dict(id=i, got=r["pkgcore"]) for i, r in enumerate(self.rows)]

	def test_recorded_answers(self):
		self.assertEqual(compare(self.cases, self.portage, self.pkgcore), self.rows)

	def test_incomplete_and_reordered(self):
		with self.assertRaises(ValueError):
			compare(self.cases, self.portage, reversed(self.pkgcore))
		with self.assertRaises(ValueError):
			compare(self.cases[:-1], self.portage[:-1], self.pkgcore[:-1])
		self.cases[1]["args"] = self.cases[0]["args"]
		with self.assertRaises(ValueError):
			compare(self.cases, self.portage, self.pkgcore)

	def test_controller_checks_remain_required(self):
		for name in ("TestPMSEAPIEvent/7", "TestPMSWorkerEAPI/7/future"):
			self.assertIn(name, CHECKS["pms"]["internal/phaseproto"])
			self.assertNotIn(name, worker_cases("7"))
