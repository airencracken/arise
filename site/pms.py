"""Section links for cases with a reviewed reference in all three PMS editions."""

# Each row names the subject of the test. A section can contain additional
# requirements that the named case does not exercise.
WORKER_SECTIONS = {
	"TestSupportedEAPIDefaultAndLifecycleMatrix": ("9.1",),
	"TestBashWorkerElogInCommandSubstitution": ("12.3.5",),
	"TestPMSShell": ("6",),
	"TestPMSDefaultPrepare": ("9.1.5",),
	"TestPMSDefaultTestTarget": ("9.1.8",),
	"TestPMSPhaseDirectories": ("9.1.1", "9.1.17"),
	"TestPMSUserPatchLocation": ("12.3.7",),
	"TestPMSPatchDirectory": ("12.3.7",),
	"TestPMSExternalCommands": ("12.3.1", "12.3.8", "12.3.9"),
	"TestPMSMetadataInheritance": ("10.2",),
	"TestPMSPhaseRequiredUse": ("7.3.4",),
	"TestPMSMagicEclassVariables": ("10.1",),
	"TestPMSProfileRestoredEnvironment": ("11.1", "11.2"),
	"TestPMSProfilePhaseEnvironment": ("11.1",),
	"TestPMSUseAndListHelpers": ("12.3.12", "12.3.13"),
	"TestPMSUseQueryDomain": ("12.3.12",),
	"TestPMSQueryDomains": ("12.3.4",),
	"TestPMSCompressedMtime": ("13.3",),
	"TestPMSVersionHelpers": ("12.3.14",),
	"TestPMSRootNormalization": ("11.1",),
	"TestPMSBannedCommands": ("12.3.2",),
}

# The numeric anchors in the official HTML differ by edition. Column order
# is PMS 7, 8, 9. The USE state constraints moved from §8.2.7 to §7.3.4.
ANCHORS = {
	"6": (58, 58, 60),
	"7.3.4": (80, 66, 68),
	"9.1": (85, 85, 87),
	"9.1.1": (86, 86, 88),
	"9.1.5": (90, 90, 92),
	"9.1.8": (93, 93, 95),
	"9.1.17": (102, 102, 104),
	"10.1": (105, 105, 107),
	"10.2": (106, 106, 108),
	"11.1": (109, 109, 111),
	"11.2": (114, 114, 116),
	"12.3.1": (121, 121, 123),
	"12.3.2": (122, 122, 124),
	"12.3.4": (124, 124, 126),
	"12.3.5": (125, 125, 127),
	"12.3.7": (127, 127, 129),
	"12.3.8": (128, 128, 130),
	"12.3.9": (129, 129, 131),
	"12.3.12": (132, 132, 134),
	"12.3.13": (133, 133, 135),
	"12.3.14": (134, 134, 136),
	"13.3": (143, 143, 145),
}


def worker_references(case, eapi):
	if eapi not in ("7", "8", "9"):
		return
	name = case.partition("/")[0]
	sections = WORKER_SECTIONS.get(name, ())
	if name == "TestPMSPhaseDirectories" and case.endswith("/fallback"):
		sections = ("9.1.1",)
	elif name == "TestPMSExternalCommands" and case.endswith("/fatal"):
		sections = ("12.3.1", "12.3.9")
	for section in sections:
		anchor = ANCHORS[section][int(eapi) - 7]
		number = "8.2.7" if section == "7.3.4" and eapi == "7" else section
		yield number, f"https://projects.gentoo.org/pms/{eapi}/pms.html#x1-{anchor}000{number}"
