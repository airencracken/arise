import unittest

from check_compatibility import discrepancies, worker_cases
from check_pms_environments import verify_cases, compare_flags


class EvidenceTest(unittest.TestCase):
	def test_requires_individual_eapi_results(self):
		events = [{"Action": "pass", "Test": name} for name in ["Worker", "Worker/7", "Worker/8"]]
		self.assertEqual(discrepancies(events, ["Worker/7", "Worker/8", "Worker/9"]), ["Worker/9"])

	def test_failed_or_skipped_children_block_passing_parent(self):
		for action in ("fail", "skip"):
			events = [{"Action": "pass", "Test": "Worker"}, {"Action": action, "Test": "Worker/9"}]
			self.assertEqual(discrepancies(events, ["Worker"]), ["Worker/9"])

	def test_complete(self):
		self.assertEqual(discrepancies([{"Action": "pass", "Test": "Worker/9"}], ["Worker/9"]), [])


class EnvironmentTest(unittest.TestCase):
	def test_requires_specific_worker_results(self):
		cases = worker_cases("7")
		log = "\n".join("    --- PASS: " + case + " (0.01s)" for case in cases)
		self.assertGreater(verify_cases(log, ["7"]), 0)
		with self.assertRaises(ValueError):
			verify_cases(log, ["7", "8"])
		for result in ("SKIP", "FAIL", "MISSING"):
			with self.assertRaises(ValueError):
				verify_cases(log.replace("PASS: TestPMSWorkerStartup/7/unset", result + ": TestPMSWorkerStartup/7/unset"), ["7"])

	def test_requires_every_compatible_eapi(self):
		log = "\n".join("--- PASS: " + case for case in worker_cases("8"))
		with self.assertRaises(ValueError):
			verify_cases(log, ["7", "8"])
		log += "\n" + "\n".join("--- PASS: " + case for case in worker_cases("7"))
		self.assertEqual(verify_cases(log, ["7", "8"]), 759)

	def test_requires_command_results(self):
		cases = worker_cases("9")
		log = "\n".join("--- PASS: " + case for case in cases)
		self.assertEqual(verify_cases(log, ["9"]), 386)
		for case in ("WorkingDirectory/9/inherited", "UnpackBehavior/9/status", "InstallDocs/9/declared", "Edo/9/fatal",
				"DebugOutput/9", "SystemCommands/9/find-xargs", "Output/9/stop",
				"InstallPayload/9/prefix", "ImageCommands/9/boundary", "ImageCommands/9/traversal", "ImageCommands/9/nofollow",
				"CommandStatus/9", "NonfatalInvocation/9/leading-dash", "BannedCommands/9/domo", "Pipeline/9/last",
				"ErrorCommands/9/subshell", "ExternalCommands/9/split", "InstallFailures/9/docinto",
				"InstallCommands/9/terminal", "InstallCommands/9/library-prefix", "Staging/9/compressed",
				"ListSemantics/9/use-case", "VersionSemantics/9/replacing", "VersionNamespace/9/fields",
				"PackageState/9/split", "LifecycleEnvironment/9/unmerge", "LifecycleEnvironment/9/binary",
				"BuildEnvironment/9/language", "BuildEnvironment/9/prefix",
				"LiteralOptions/9/pipeline", "PatchFailure/9/recover", "PatchOperands/9/stop", "VariableTable/9", "PhaseVariables/9/global/native", "PhaseVariables/9/pkg_postinst/prefix", "ResumedVariables/9/empty",
				"EnvironmentCorpus/9/external/split", "PhaseBoundary/9/group", "DirectEnvironmentUnset/9",
				"PhaseRequiredUse/9/direct", "PhaseRequiredUse/9/wrapped",
				"EconfOptions/9", "EconfLayout/9/cross", "EconfContext/9/readonly",
				"EmakeInvocation/9/nonfatal", "LibraryDestination/9/fallback", "LibdirLookup/9/nested", "SandboxCommands/9/addread"):
			with self.subTest(case=case), self.assertRaisesRegex(ValueError, case):
				verify_cases(log.replace("--- PASS: TestPMS" + case, ""), ["9"])

	def test_prefixed_eapi_results_are_required(self):
		cases = worker_cases("7")
		missing = "TestSupportedEAPIDefaultAndLifecycleMatrix/EAPI-7"
		log = "\n".join("--- PASS: " + case for case in cases if case != missing)
		with self.assertRaisesRegex(ValueError, missing):
			verify_cases(log, ["7"])

	def test_profile_flags_compare_sets(self):
		self.assertEqual(compare_flags("ssl systemd", "systemd  ssl"), 2)
		for actual in ("ssl", "ssl systemd split-usr", "ssl systemd -split-usr"):
			with self.assertRaises(ValueError):
				compare_flags("ssl systemd", actual)


if __name__ == "__main__":
	unittest.main()
