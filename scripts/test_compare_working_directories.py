from pathlib import Path
import unittest

from compare_working_directories import observation


class DirectoryComparison(unittest.TestCase):
	def test_phase_evidence(self):
		work = Path("/tmp/with space/work")
		source = work / "state-probe-1"
		error = f"ERROR: app-misc/state-probe-1 failed (test phase):\nsource directory '{source}' doesn't exist"
		for code in (0, 1):
			self.assertEqual(observation(code, error, work, "test"), dict(exit=code, result="reject"))
		for path, label in ((work, "WORKDIR"), (source, "S")):
			self.assertEqual(observation(0, f"PMS_CWD {path}\n", work, "test"), dict(exit=0, result=label))
		marker = f"PMS_CWD {work}\n"
		for code, log in ((0, ""), (1, marker), (0, marker * 2), (0, marker + error),
				(0, error.replace("test phase", "compile phase")), (0, "PMS_CWD /tmp"),
				(1, "source directory 'other' doesn't exist"), (0, "ERROR: setup failed\n" + marker)):
			with self.subTest(log=log), self.assertRaises(ValueError):
				observation(code, log, work, "test")
