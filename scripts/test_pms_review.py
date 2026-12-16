import contextlib
import io
import sys
import unittest
from unittest.mock import patch

import pms_review


class ReviewTest(unittest.TestCase):
	def setUp(self):
		self.rows = pms_review.read_queue()

	def test_inventory(self):
		pms_review.validate(self.rows)
		for rows in (self.rows[1:], self.rows + self.rows[:1]):
			with self.assertRaises(ValueError):
				pms_review.validate(rows)

	def test_invalid_evidence(self):
		for updates in ({"Status": "checked", "Evidence": "-"}, {"Status": "skip"},
				{"Status": "checked", "Evidence": "/etc/passwd"},
				{"Case": "TestMissing"}, {"Case": "TestPMSProfileStacking/8"}):
			with self.subTest(updates=updates), self.assertRaises(ValueError):
				pms_review.validate([self.rows[0] | updates, *self.rows[1:]])

	def test_scope(self):
		for row in self.rows:
			if row["Work"] == "CWD":
				row.update(Status="checked", Evidence="scripts/test_pms_review.py")
			if row["Work"] == "EAPI":
				row["Status"] = "missing"
		with patch.object(pms_review, "read_queue", return_value=self.rows), contextlib.redirect_stdout(io.StringIO()):
			with patch.object(sys, "argv", ["review", "CWD", "--eapi", "7", "--require-closed"]):
				self.assertEqual(pms_review.main(), 0)
			with patch.object(sys, "argv", ["review", "--require-closed"]):
				self.assertEqual(pms_review.main(), 1)
			with patch.object(sys, "argv", ["review", "CWD", "--eapi", "9"]), contextlib.redirect_stderr(io.StringIO()):
				with self.assertRaises(SystemExit) as error:
					pms_review.main()
				self.assertEqual(error.exception.code, 2)
