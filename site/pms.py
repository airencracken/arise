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

REBUILD_SECTIONS = {
	"TestPMSCrossRootExclusion": ("11.3",),
	"TestPMSPhaseExclusivity": ("11.3",),
	"TestPMSRevisionIdentity": ("11.1",),
	"TestPMSRestrictedSourcePhase": ("7.3.6", "9.1.16"),
	"TestPMSBuildRequiredUse": ("7.3.4",),
	"TestPMSReplacementRequiredUse": ("7.3.4", "11.1.1"),
	"TestPMSLegacyPostrm": ("9.1.13",),
	"TestPMSBinaryRequiredUse": ("7.3.4",),
	"TestPMSBinaryBuildOrder": ("9.1.2", "9.2", "11.1"),
	"TestPMSBinaryReplacementOrder": ("9.1.2", "9.2", "11.1.2", "11.3"),
	"TestPMSBinarySlotMoveOrder": ("9.2", "11.1.2"),
	"TestPMSBuiltFlagDomain": ("7.3.4", "11.1.1"),
	"TestPMSImplicitIUSE": ("11.1.1",),
	"TestPMSMultipleReplacements": ("9.2", "11.1.2"),
	"TestPMSReplacementPhases": ("9.2", "11.1.2"),
	"TestPMSPrefixLifecycle": ("11.1.3", "11.1.2"),
	"TestPMSPrefixQueryDomains": ("11.1.3", "12.3.4"),
	"TestPMSPrefixSlotBindings": ("8.3.3", "11.1.3"),
}

CASE_SECTIONS = {
	"internal/phaseproto": WORKER_SECTIONS,
	"internal/rebuild": REBUILD_SECTIONS,
	"internal/resolve": {"TestPMSDowngradePlan": ("9.2",)},
}
PMS7_NUMBERS = {"7.3.4": "8.2.7", "7.3.6": "8.2.8", "8.3.3": "8.2.6.3"}

# The numeric anchors in the official HTML differ by edition. Column order
# is PMS 7, 8, 9. The keys follow the numbering in PMS 9.
ANCHORS = {
	"6": (58, 58, 60),
	"7.3.4": (80, 66, 68),
	"7.3.6": (81, 68, 70),
	"8.3.3": (78, 82, 84),
	"9.1": (85, 85, 87),
	"9.1.1": (86, 86, 88),
	"9.1.2": (87, 87, 89),
	"9.1.5": (90, 90, 92),
	"9.1.8": (93, 93, 95),
	"9.1.13": (98, 98, 100),
	"9.1.16": (101, 101, 103),
	"9.1.17": (102, 102, 104),
	"9.2": (103, 103, 105),
	"10.1": (105, 105, 107),
	"10.2": (106, 106, 108),
	"11.1": (109, 109, 111),
	"11.1.1": (110, 110, 112),
	"11.1.2": (111, 111, 113),
	"11.1.3": (112, 112, 114),
	"11.2": (114, 114, 116),
	"11.3": (115, 115, 117),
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


def case_references(package, case, eapi):
	if eapi not in ("7", "8", "9"):
		return
	name = case.partition("/")[0]
	sections = CASE_SECTIONS.get(package, {}).get(name, ())
	if not sections:
		return
	if name == "TestPMSPhaseDirectories" and case.endswith("/fallback"):
		sections = ("9.1.1",)
	elif name == "TestPMSExternalCommands" and case.endswith("/fatal"):
		sections = ("12.3.1", "12.3.9")
	for section in sections:
		anchor = ANCHORS[section][int(eapi) - 7]
		number = PMS7_NUMBERS.get(section, section) if eapi == "7" else section
		yield number, f"https://projects.gentoo.org/pms/{eapi}/pms.html#x1-{anchor}000{number}"
