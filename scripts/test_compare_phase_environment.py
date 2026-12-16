import unittest

from compare_phase_environment import observation


class PhaseComparison(unittest.TestCase):
	def test_ordered_markers(self):
		log = "".join("PMS_ENV_PHASE " + name + "\n" for name in
			("pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile", "src_install"))
		ok = log + "PMS_ENV_OK\n"
		self.assertEqual(observation(0, ok)["result"], "pass")
		for incomplete in (log, "PMS_ENV_OK\n", ok + ok, ok.replace("src_install", "src_unpack"),
				ok.replace("src_prepare", "src_configure"), "failed creating directory"):
			with self.assertRaises(ValueError):
				observation(0, incomplete)
		with self.assertRaises(ValueError):
			observation(1, ok)

	def test_zero_exit_after_die(self):
		log = "PMS_ENV_PHASE pkg_setup\n * ERROR: app-misc/state-probe-1::gentoo failed (setup phase):\n"
		for code in (0, 1):
			result = observation(code, log + " \033[31m*\033[0m   forbidden shell GZIP pkg_setup\n")
			self.assertEqual(result, dict(exit=code, result="forbidden shell GZIP pkg_setup"))
		with self.assertRaises(ValueError):
			observation(1, log + " * cannot create build directory\n")
