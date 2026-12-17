import unittest

from compare_test_targets import observation


class TargetComparison(unittest.TestCase):
	def test_requires_phase_entry_and_exact_outcome(self):
		for marker, result in (("PMS_CHECK\n", "check"), ("PMS_TEST\n", "test"), ("", "skip")):
			log = "PMS_ENTER\n" + marker + "PMS_RETURN\n"
			self.assertEqual(observation(0, log), result)
			for code, broken in ((1, log), (0, log + log), (0, "ERROR: setup failed\n" + log)):
				with self.assertRaises(ValueError):
					observation(code, broken)
		error = "PMS_ENTER\nNo rule to make target 'check'.\nfailed (test phase)"
		for code in (0, 1):
			self.assertEqual(observation(code, error), "abort")
		for broken in ("", "PMS_ENTER\n", error.replace("test phase", "setup phase"), error + "\nPMS_RETURN"):
			with self.assertRaises(ValueError):
				observation(0, broken)
