"""Section links for cases with a reviewed reference in all three PMS editions."""


def detailed_sections(edition):
	"""Lowest-level numbered headings in chapters 2–14 of the Gentoo PMS.

	Keep this inventory independent of the case mapping. The tables of
	contents at https://projects.gentoo.org/pms/{edition}/pms.html give
	the last subsection number for each consecutive group below.
	"""
	sections = set("3.2 3.3 3.4 4.1 4.2 4.3 4.5 4.6 4.7.1 5.1 6 7.1 7.2 7.4 8.1 9.2 "
		"11.2 11.3 12.1.1 12.2 13.1 13.4.1 13.5 13.6 14.1 14.2".split())
	groups = {
		"2": 3, "3.1": 8, "4.4": 4, "5.2": 11, "5.3": 2, "7.3": 3,
		"8.2": 5, "9.1": 17, "10": 3, "11.1": 4, "12.3": 17, "13.2": 2, "13.3": 3,
	}
	if edition == "7":
		groups["8.2.6"] = 4
		sections.update(("8.2.7", "8.2.8", "8.2.9", "8.2.10"))
	elif edition in ("8", "9"):
		groups["7.3"] = 7
		groups["8.3"] = 4
	else:
		raise ValueError(f"unknown PMS edition {edition}")
	if edition == "9":
		sections.update(("3.1.9", "5.2.12", "14.3"))
	for prefix, last in groups.items():
		sections.update(f"{prefix}.{n}" for n in range(1, last + 1))
	return sections


# Each row names the subject of the test. A section can contain additional
# requirements that the named case does not exercise.
WORKER_SECTIONS = {
	"TestSupportedEAPIDefaultAndLifecycleMatrix": ("9.1",),
	"TestBashWorkerElogInCommandSubstitution": ("12.3.5",),
	"TestPMSOutput": ("12.3.5",),
	"TestPMSCommandStatus": ("12.3.1", "12.3.6"),
	"TestPMSNonfatalInvocation": ("12.3.1",),
	"TestPMSInstallFailures": ("12.3.1",),
	"TestPMSBuildEnvironment": ("11.1",),
	"TestPMSSystemCommands": ("12.1.1",),
	"TestPMSWorkerNamespace": ("12.3.17",),
	"TestPMSHelperNamespace": ("12.3.17",),
	"TestPMSShell": ("6",),
	"TestPMSWorkerStartup": ("11.1",),
	"TestPMSWorkerEAPI": ("2.1", "7.3.1"),
	"TestPMSEAPIEvent": ("7.3.1",),
	"TestPMSMultilineState": ("11.2",),
	"TestPMSPackageState": ("11.2",),
	"TestPMSDefaultPrepare": ("9.1.5",),
	"TestPMSDefaultBuild": ("9.1.3", "9.1.4", "9.1.6", "9.1.7", "9.1.8", "9.1.9", "9.1.10"),
	"TestPMSUnpack": ("12.3.15",),
	"TestPMSUnpackBehavior": ("12.3.15",),
	"TestPMSInstallDocs": ("12.3.15",),
	"TestPMSDebugOutput": ("12.3.16",),
	"TestPMSEconfOptions": ("12.3.8", "12.3.15"),
	"TestPMSEconfLayout": ("11.1", "12.3.8"),
	"TestPMSEconfContext": ("12.3.8",),
	"TestPMSEmakeInvocation": ("12.3.8",),
	"TestPMSLibdirLookup": ("12.3.15", "12.3.17"),
	"TestPMSDebugCommands": ("12.3.16",),
	"TestPMSEdo": ("12.3.15",),
	"TestPMSDefaultTestTarget": ("9.1.8",),
	"TestPMSConfigConsole": ("9.1.14",),
	"TestPMSWorkingDirectory": ("9.1.1", "9.1.8"),
	"TestPMSPhaseDirectories": ("9.1.1", "9.1.14", "9.1.15", "9.1.17"),
	"TestPMSUserPatchLocation": ("12.3.7",),
	"TestPMSLibraryDestination": ("12.3.9",),
	"TestPMSPatchDirectory": ("12.3.7",),
	"TestPMSPatchOperands": ("12.3.7",),
	"TestPMSLiteralOptions": ("12.3.9",),
	"TestPMSPatchFailure": ("12.3.7",),
	"TestPMSSandboxCommands": ("12.3.3",),
	"TestPMSErrorCommands": ("12.3.6",),
	"TestPMSPipeline": ("12.3.6",),
	"TestPMSExternalCommands": ("12.3.1", "12.3.8", "12.3.9"),
	"TestPMSProperties": ("7.3.5",),
	"TestPMSMetadataInheritance": ("3.1.6", "7.3", "10.2"),
	"TestPMSEclassExports": ("10.3",),
	"TestPMSPhaseRequiredUse": ("7.3.4",),
	"TestPMSMagicEclassVariables": ("7.4", "10.1"),
	"TestPMSProfileRestoredEnvironment": ("11.1", "11.2"),
	"TestPMSProfilePhaseEnvironment": ("11.1",),
	"TestPMSDirectEnvironmentUnset": ("5.3.2", "11.1"),
	"TestPMSPhaseBoundary": ("11.1",),
	"TestPMSVariableTable": ("11.1",),
	"TestPMSPhaseVariables": ("11.1",),
	"TestPMSResumedVariables": ("11.1", "11.2"),
	"TestPMSEnvironmentCorpus": ("11.1",),
	"TestPMSLifecycleEnvironment": ("11.1", "11.1.2"),
	"TestPMSUseAndListHelpers": ("12.3.12", "12.3.13"),
	"TestPMSUseQueryDomain": ("12.3.12",),
	"TestPMSQueryDomains": ("12.3.4",),
	"TestPMSInstallCommands": ("12.3.9",),
	"TestPMSInstallDestinations": ("12.3.10",),
	"TestPMSInstallPayload": ("12.3.9",),
	"TestPMSImageCommands": ("12.3.9", "12.3.11", "12.3.17"),
	"TestPMSStaging": ("12.3.11",),
	"TestPMSStripPolicy": ("12.3.11", "11.1.3"),
	"TestPMSCompressedMtime": ("13.3",),
	"TestPMSListSemantics": ("12.3.13",),
	"TestPMSVersionSemantics": ("12.3.14",),
	"TestPMSVersionHelpers": ("12.3.14", "3.3"),
	"TestPMSVersionNamespace": ("12.3.14", "12.3.17"),
	"TestPMSRootNormalization": ("11.1",),
	"TestPMSBannedCommands": ("12.3.2",),
}

REBUILD_SECTIONS = {
	"TestPMSSavedProfile": ("9.1", "11.1", "11.2"),
	"TestPMSInstalledState": ("9.1", "9.1.12", "9.1.13", "9.1.14", "9.1.15", "9.2", "11.2"),
	"TestPMSInstalledOverlay": ("9.1", "9.1.12", "9.1.13", "9.1.14", "9.1.15", "11.2"),
	"TestPMSInstalledDetached": ("9.1", "9.1.15", "12.3.4"),
	"TestPMSPrefixConfigReset": ("5.3.1", "5.3.2", "13.3.3"),
	"TestPMSDirectMerge": ("13.3.3", "13.4.1"),
	"TestPMSQueryEAPI": ("2.1", "12.3.4"),
	"TestPMSConfigDependencies": ("8.1", "8.3.3", "8.3.4", "9.1.14"),
	"TestPMSCrossRootExclusion": ("8.1", "11.3"),
	"TestPMSPhaseExclusivity": ("11.3",),
	"TestPMSRevisionIdentity": ("11.1",),
	"TestPMSRestrictedSourcePhase": ("7.3.6", "9.1.16"),
	"TestInteractiveSourcePreflight": ("7.3.5",),
	"TestInteractiveInstalledConfig": ("7.3.5", "9.1.14"),
	"TestPMSMetadataInvariance": ("7.1",),
	"TestPMSPrivilegedTests": ("7.3.5", "7.3.6", "9.1.8"),
	"TestPMSBuildRequiredUse": ("7.3.4",),
	"TestPMSReplacementRequiredUse": ("7.3.4", "11.1.1"),
	"TestPMSLegacyPostrm": ("9.1.13",),
	"TestPMSBinaryRequiredUse": ("7.3.4",),
	"TestPMSPrefixBinaryBuildOrder": ("9.1.3", "9.1.10", "9.1.11", "9.2", "11.1.3", "11.1.4"),
	"TestPMSBinaryStartup": ("6", "11.1", "11.2"),
	"TestPMSSourcePhaseOrder": ("9.1.2", "9.1.8", "9.2"),
	"TestPMSBinaryBuildOrder": ("9.1.2", "9.1.3", "9.1.10", "9.1.11", "9.2", "11.1"),
	"TestPMSPrefixBinaryReplacementOrder": ("9.2", "11.1.2", "11.1.3", "11.3"),
	"TestPMSBinaryReplacementOrder": ("9.1.2", "9.2", "11.1.2", "11.3"),
	"TestPMSBinarySlotMoveOrder": ("9.2", "11.1.2"),
	"TestPMSBuiltFlagDomain": ("7.3.4", "11.1.1"),
	"TestPMSImplicitIUSE": ("11.1.1",),
	"TestPMSMultipleReplacements": ("9.2", "11.1.2"),
	"TestPMSReplacementPhases": ("9.2", "11.1.2"),
	"TestPMSIdentityTransition": ("4.4.4", "9.2", "11.1", "11.1.1", "11.2"),
	"TestPMSArchitectureBinding": ("8.3.3", "11.1.1"),
	"TestPMSArchitecturePolicy": ("7.3.6", "9.1.8", "11.1.1"),
	"TestPMSConnectedVariables": ("11.1", "11.2"),
	"TestPMSPrefixLifecycle": ("11.1.3", "11.1.2"),
	"TestPMSPrefixQueryDomains": ("11.1.3", "12.3.4"),
	"TestPMSRequiredSlotBinding": ("8.3.3",),
	"TestPMSPrefixSlotBindings": ("8.3.3", "11.1.3"),
}

CASE_SECTIONS = {
	"internal/eapi": {"TestPMSTableCapabilities": ("2.1", "5.2.5", "7.3", "8.1")},
	"cmd/arise-pms-adapter": {"TestPMSProfilePolicy": ("5.2.12",)},
	"internal/ebuild": {"TestPMSEAPIHeaders": ("7.3.1",)},
	"internal/phaseproto": WORKER_SECTIONS,
	"internal/vdbrepair": {
		"TestPMSRepairAtomGrammar": ("8.3", "8.3.1", "8.3.3"),
		"TestPMSRepairHeader": ("2.1", "7.3.1", "14.1"),
	},
	"internal/audit": {"TestPMSCleanerEAPI": ("2.1",)},
	"internal/installedquery": {"TestPMSQueryReadOrder": ("2.1", "12.3.4"),
		"TestMatchAndBestHonorVersionsSlotsRepositoriesAndUse": ("12.3.4",)},
	"internal/preserved": {"TestPMSLinkageEAPI": ("2.1",)},
	"internal/recoveryset": {"TestPMSRecoveryEAPI": ("2.1",)},
	"internal/rebuild": REBUILD_SECTIONS,
	"cmd/arise": {
		"TestPMSUpgradeAssertions": ("7.3.4", "8.2.4", "11.1.1"),
		"TestPMSDoctorAtomGrammar": ("8.2", "8.3", "8.3.1", "8.3.3"),
		"TestPMSIndexBoundary": ("2.1", "7.3.1", "14.1"),
		"TestPMSIndexSnapshotNames": ("3.1.3", "3.1.4"),
		"TestPMSInstalledListEAPI": ("2.1",),
		"TestPMSPreservedSlotEAPI": ("2.1", "7.3.1"),
		"TestPMSPlanEffectiveUse": ("8.3.4", "11.1.1"),
		"TestPMSRemovalTool": ("8.1", "9.1.10", "9.1.11", "9.1.12", "9.1.13", "12.3.4"),
		"TestPMSStandaloneHooks": ("8.1", "9.1", "9.1.3", "9.1.10", "9.1.11", "9.1.12", "9.1.13", "9.1.14", "11.2"),
		"TestPMSUninstallOrder": ("8.1", "8.2.2"),
		"TestPMSConfigPrompt": ("9.1.14", "11.1.3"),
		"TestPMSBuildRootAudit": ("8.1", "11.1.3"),
		"TestPMSBuildRootPlanning": ("8.1", "11.1.3"),
		"TestPMSFetchOnlyNofetch": ("9.1.16",),
		"TestPMSFetchRequests": ("7.3.2", "7.3.6"),
		"TestPMSFetchTargetArch": ("7.3.2", "7.3.6"),
		"TestPMSFetchOnlyPolicy": ("7.3.2", "7.3.6"),
		"TestPMSUseDescriptions": ("4.4.3",),
		"TestPMSLicensePaths": ("4.5",),
		"TestPMSInfoPackages": ("4.4",),
		"TestPMSInfoGlobalUse": ("5.2.12", "5.3.2", "11.1.1"),
		"TestPMSProfileCatalogAliases": ("4.4.1",),
		"TestPMSProfileCatalog": ("4.4.1",),
		"TestPMSProfileDeprecation": ("5.2.3",),
	},
	"internal/binpkg": {
		"TestPMSMissingBinaryEAPI": ("2.1",),
		"TestPMSRecoveryIdentity": ("2.1",),
		"TestPMSExtractionEAPI": ("2.1",),
		"TestPMSBinaryImage": ("13.3.2", "13.4.1", "13.5"),
	},
	"internal/executor": {
		"TestPMSLicenseFiles": ("4.5", "7.3"),
		"TestPMSFrozenDeclarations": ("7.1",),
		"TestPMSBlockExecution": ("8.1", "8.3.2", "9.2"),
		"TestPMSBlockPhases": ("8.1", "8.3.2", "9.2"),
		"TestPMSConcurrentInstalls": ("11.3",),
	},
	"internal/fetch": {
		"TestPMSNamedMirrors": ("4.4.2",),
		"TestPMSFTP": ("7.3", "7.3.2"),
		"TestPMSFlatFilename": ("7.3.2", "7.3.6"),
		"TestPMSFetchRestrictions": ("7.3.2", "7.3.6"),
	},
	"internal/merge": {
		"TestPMSUnknownOwner": ("2.1",),
		"TestPMSImageBoundary": ("13.6",),
		"TestPMSHardlink": ("13.3.1", "13.3.2", "13.5"),
		"TestPMSDirectoryAlias": ("13.2", "13.2.1"),
		"TestPMSMerge": ("13.2.1", "13.3.1", "13.3.2", "13.4", "13.4.1"),
		"TestPMSMergeAtomGrammar": ("8.3", "8.3.1", "8.3.3"),
		"TestPMSMergeRequiredUse": ("7.3.4",),
		"TestPMSProtection": ("13.3.2", "13.3.3"),
		"TestPMSPendingConfiguration": ("13.3.3",),
		"TestPMSProtectedConfigLink": ("13.3.3",),
	},
	"internal/moveinst": {
		"TestPMSTreeUpdates": ("4.4.4",),
		"TestPMSUpdateFiles": ("4.4.4",),
		"TestPMSVersionedSlotMoves": ("4.4.4", "8.3.3"),
	},
	"internal/packageinspect": {
		"TestPMSInspectAtomGrammar": ("8.3", "8.3.1", "8.3.3"),
		"TestPMSInspectEAPI": ("2.1",),
		"TestPMSInspectCache": ("2.1", "7.3.1", "14.1"),
		"TestPMSInspectIUSE": ("7.3",),
		"TestPMSInspectRequiredUse": ("7.3.4", "11.1.1"),
	},
	"internal/vdb": {
		"TestPMSRemovalMetadata": ("7.4",),
		"TestPMSInventoryEAPIDamagedFields": ("2.1",),
		"TestPMSInventoryNames": ("3.1.3", "3.1.5"),
		"TestPMSInstalledNames": ("3.1.1", "3.1.2"),
	},
	"internal/depstring": {
		"TestPMSAtomGrammar": ("8.2", "8.3", "8.3.1"),
		"TestPMSGroupSyntax": ("8.2",),
	},
	"internal/planadapter": {
		"TestPMSPackageChoices": ("8.2.3",),
		"TestPMSSlotRanking": ("8.1", "8.3.3"),
		"TestPMSRetiringSlots": ("8.1", "8.3.3"),
		"TestPMSBindingSchedules": ("8.1", "8.3.3"),
		"TestPMSPostBatch": ("8.1", "8.2.3"),
		"TestPMSUsableProvider": ("8.1", "8.2.3"),
		"TestPMSSlotBarrier": ("8.1", "8.3.3"),
		"TestPMSProviderFlags": ("8.3.4",),
		"TestPMSRecordedDeclarations": ("11.1.1",),
		"TestPMSUseReplay": ("7.3.4", "8.2.4", "11.1.1"),
		"TestPMSUseChoices": ("7.3.4", "8.2.1", "8.2.2"),
		"TestPMSConditionalAlternative": ("8.2.1", "8.2.2", "8.2.3"),
		"TestPMSBlockCorpus": ("8.3.2",),
		"TestPMSFreezeBlocker": ("8.1", "8.3.2"),
		"TestPMSJointRemoval": ("8.1", "8.2.1", "8.2.3", "8.3.3"),
		"TestPMSInheritedRemoval": ("8.1", "8.3.2"),
		"TestPMSUnmergePermutations": ("8.1", "8.2.1", "8.2.3"),
		"TestPMSRemovalAlternative": ("8.1", "8.2.3"),
		"TestPMSUpgradePermutations": ("8.1", "8.2.1", "8.2.3", "8.3.2"),
		"TestPMSReplacementBlock": ("8.2.3", "8.3.2", "9.2"),
		"TestPMSDepartingBlock": ("8.1", "8.3.2"),
		"TestPMSMixedDeparture": ("8.1", "8.3.2"),
		"TestPMSSlotMove": ("7.2", "11.1.2"),
	},
	"internal/integration/retry": {
		"TestPMSInterruptedUpgrade": ("9.2", "11.3"),
	},
	"internal/graph": {
		"TestPMSHomepage": ("7.3", "8.2", "8.2.2"),
	},
	"internal/metadata": {
		"TestPMSHomepageCache": ("7.3", "8.2", "14.1"),
		"TestPMSCacheInheritance": ("7.4", "14.1"),
	},
	"internal/integration": {
		"TestPMSMetadataCorpus": ("7.2", "7.3", "7.3.7", "7.4"),
		"TestPMSRemovalExecution": ("8.1", "9.1.12", "9.1.13", "9.2"),
		"TestPMSBuildAvailability": ("8.1", "11.1.3", "12.3.4"),
		"TestPMSRecipeTree": ("4.3",),
		"TestPMSMountedRepository": ("4.1", "4.3", "4.4"),
		"TestPMSTreeReaders": ("4.1", "4.2", "4.3"),
		"TestPMSBatchExecution": ("8.1", "8.3.3", "9.2", "12.3.4"),
		"TestPMSPhaseExecution": ("8.1", "12.2"),
	},
	"internal/planvalidate": {
		"TestPMSPlanAtomGrammar": ("8.3", "8.3.1", "8.3.3"),
		"TestPMSUseRecovery": ("7.3.4", "8.2.4", "11.1.1"),
		"TestPMSArchiveGrammar": ("8.3", "8.3.1", "11.1.1"),
		"TestPMSBindingRoots": ("8.1", "8.3.3", "11.1.3"),
		"TestPMSPredictedSlotBinding": ("8.3.3",),
		"TestPMSRemovalAvailability": ("8.1", "8.2.3", "8.3.2"),
		"TestPMSPhaseAvailability": ("8.1",),
		"TestPMSFrozenLicense": ("7.3", "8.2.1", "8.2.2", "8.2.3", "11.1.1"),
		"TestPMSPhaseAlternatives": ("8.1", "8.2.3", "8.3.4"),
		"TestPMSUseDependencyCorpus": ("8.3.4",),
		"TestPMSDependencyFlagDomain": ("8.2.2", "8.3.4", "11.1.1"),
		"TestPMSStrongBlockTransition": ("8.3.2",),
		"TestPMSWeakSelfBlock": ("8.3.2",),
	},
	"internal/portage": {
		"TestPMSPackageRuleRemoval": ("5.2.1", "5.2.5", "5.2.10"),
		"TestPMSProfileLists": ("5.1", "5.2.1", "5.2.5", "5.2.6", "5.2.8"),
		"TestPMSMaskExplanation": ("5.2.8",),
		"TestPMSUnselectedProfile": ("4.4", "5.1"),
		"TestPMSProfileDirectories": ("5.2.5", "5.2.9"),
		"TestPMSProfileIncrementalGroups": ("5.3.1", "5.3.2"),
		"TestPMSProfileStacking": ("5.3.1", "5.3.2"),
		"TestPMSProfileSelfReference": ("5.2.4", "5.3.1"),
		"TestPMSProfileCorpus": ("5.2.4", "5.3.1"),
		"TestPMSProfileRoot": ("3.1.5", "4.4", "5.2.1", "5.2.2", "5.2.3"),
		"TestPMSProfileVariables": ("5.2.4", "5.3.1", "5.3.2", "11.1", "11.1.1"),
		"TestPMSProfileDecisionTable": ("5.2.12",),
		"TestPMSProfileLinks": ("5.2", "5.2.8"),
		"TestPMSProfileLogicalLines": ("5.2.4",),
		"TestPMSProfileRestrictionConflicts": ("5.2.12",),
		"TestPMSProfileUSE": ("5.2.10", "5.2.12"),
	},
	"internal/repositoryquery": {
		"TestPMSDiagnosticIdentity": ("2.1",),
		"TestPMSRepositoryMaskSelection": ("4.4", "5.1"),
		"TestPMSMixedProfiles": ("5.2.1", "5.2.2"),
		"TestPMSBinaryUseIndex": ("7.3.4", "8.2.4", "11.1.1"),
		"TestPMSVisibleRequiredUse": ("7.3.4", "11.1.1"),
	},
	"internal/resolve": {
		"TestPMSSourceSelection": ("7.1", "7.3.5"),
		"TestPMSDeparture": ("8.1",),
		"TestPMSUnmergeChoices": ("8.1",),
		"TestPMSDepartureSlots": ("8.1", "8.3.3"),
		"TestPMSDepartureConflict": ("8.1", "8.3.3"),
		"TestPMSExactTransaction": ("8.1",),
		"TestPMSPhaseOrder": ("8.1",),
		"TestPMSDependencyCycle": ("8.1",),
		"TestPMSFalseCycle": ("8.1", "8.2.3"),
		"TestPMSDependencyChoices": ("8.2.2", "8.2.3"),
		"TestPMSUseDependencyCorpus": ("8.3.4",),
		"TestPMSDependencyFlagDomain": ("8.2.2", "8.3.4", "11.1.1"),
		"TestPMSDependencySpacing": ("8.2",),
		"TestPMSDowngradePlan": ("9.2",),
		"TestPMSKeywordSelection": ("3.1.8", "7.3.3"),
		"TestPMSLicenseAlternatives": ("7.3", "8.2.3"),
		"TestPMSMetadataFlagDomain": ("8.2.2", "11.1.1"),
		"TestPMSRecipeNames": ("3.1.3", "3.1.4", "3.1.7", "3.1.8", "7.2"),
		"TestPMSRequiredUse": ("7.3.4",),
		"TestPMSRequiredUseMask": ("7.3.4",),
		"TestPMSSelectiveSources": ("7.3.2", "7.3.6"),
		"TestPMSBinaryAtomGrammar": ("8.3", "8.3.1", "8.3.3"),
		"TestPMSArchiveDependencies": ("8.3", "8.3.1", "8.3.3", "11.1.3"),
		"TestPMSSourceSlotRestrictions": ("8.3.3",),
		"TestPMSStrongReplacementOrder": ("8.3.2", "9.2"),
		"TestPMSUnknownEAPI": ("2.1",),
		"TestPMSVerifyDependencyChoices": ("8.2.2", "8.2.3"),
		"TestPMSProviderQueries": ("8.3.3", "8.3.4"),
		"TestPMSProviderRepair": ("8.3.4",),
		"TestPMSNoReplaceVersions": ("3.3",),
		"TestPMSVersionSelection": ("3.2", "3.3", "8.3.1"),
	},
	"internal/worldmaint": {
		"TestPMSWorldEAPI": ("2.1", "7.3.1", "14.1"),
	},
	"internal/search": {
		"TestPMSSearchExpansion": ("2.1", "7.3.1", "14.1"),
		"TestPMSInstalledSearchEAPI": ("2.1",),
		"TestPMSBestVisibleSearch": ("7.3.3", "7.3.4"),
		"TestPMSProfileSetSearch": ("5.2.6", "5.2.7"),
	},
	"internal/ingest": {
		"TestPMSIndexEAPI": ("2.1",),
		"TestPMSIndexLengths": ("3.2",),
		"TestPMSVersionIdentity": ("3.3", "3.4"),
	},
	"internal/packagequery": {
		"TestPMSOfflineEAPI": ("2.1",),
	},
	"internal/walker": {
		"TestPMSSourceReadOrder": ("2.1", "7.3.1", "14.1"),
		"TestPMSCacheExpressions": ("4.7.1", "14.1"),
		"TestPMSCacheInvariance": ("7.1", "7.3.7"),
		"TestPMSRepositoryIdentity": ("4.1",),
		"TestPMSMasterIdentity": ("4.6", "10.1"),
		"TestPMSTreeNames": ("4.1",),
		"TestPMSCacheDeclarations": ("4.7.1",),
		"TestPMSHeaderIdentity": ("2.1", "7.3.1"),
		"TestPMSRepositoryCache": ("4.7.1", "14.1"),
		"TestPMSRepositoryLayout": ("4.2", "4.3", "4.7.1"),
		"TestPMSRepositoryProfileEAPI": ("4.4", "5.2.2"),
	},
}
# Eclass naming has its own section only in edition 9.
PMS78_NUMBERS = {"3.1.7": "3.1.6", "3.1.8": "3.1.7", "3.1.9": "3.1.8"}
PMS7_NUMBERS = {
	"7.3.2": "8.2.10", "7.3.3": "7.3.2", "7.3.4": "8.2.7", "7.3.5": "8.2.9", "7.3.6": "8.2.8", "7.3.7": "7.3.3",
	"8.3": "8.2.6", "8.3.1": "8.2.6.1", "8.3.2": "8.2.6.2", "8.3.3": "8.2.6.3", "8.3.4": "8.2.6.4",
}

# The numeric anchors in the official HTML differ by edition. Column order
# is PMS 7, 8, 9. The keys follow the numbering in PMS 9.
ANCHORS = {
	"2.1": (12, 12, 12),
	"2.2": (13, 13, 13),
	"2.3": (14, 14, 14),
	"3.1.1": (17, 17, 17),
	"3.1.2": (18, 18, 18),
	"3.1.3": (19, 19, 19),
	"3.1.4": (20, 20, 20),
	"3.1.5": (21, 21, 21),
	"3.1.6": (None, None, 22),
	"3.1.7": (22, 22, 23),
	"3.1.8": (23, 23, 24),
	"3.1.9": (24, 24, 25),
	"3.2": (25, 25, 26),
	"3.3": (26, 26, 27),
	"3.4": (27, 27, 28),
	"4.1": (29, 29, 30),
	"4.2": (30, 30, 31),
	"4.3": (31, 31, 32),
	"4.4": (32, 32, 33),
	"4.4.1": (33, 33, 34),
	"4.4.2": (34, 34, 35),
	"4.4.3": (35, 35, 36),
	"4.4.4": (36, 36, 37),
	"4.5": (37, 37, 38),
	"4.6": (38, 38, 39),
	"4.7.1": (40, 40, 41),
	"5.1": (42, 42, 43),
	"5.2": (43, 43, 44),
	"5.2.1": (44, 44, 45),
	"5.2.2": (45, 45, 46),
	"5.2.3": (46, 46, 47),
	"5.2.4": (47, 47, 48),
	"5.2.5": (48, 48, 49),
	"5.2.6": (49, 49, 50),
	"5.2.7": (50, 50, 51),
	"5.2.8": (51, 51, 52),
	"5.2.9": (52, 52, 53),
	"5.2.10": (53, 53, 54),
	"5.2.11": (54, 54, 55),
	"5.2.12": (None, None, 56),
	"5.3.1": (56, 56, 58),
	"5.3.2": (57, 57, 59),
	"6": (58, 58, 60),
	"7.1": (60, 60, 62),
	"7.2": (61, 61, 63),
	"7.3": (62, 62, 64),
	"7.3.1": (63, 63, 65),
	"7.3.2": (83, 64, 66),
	"7.3.3": (64, 65, 67),
	"7.3.4": (80, 66, 68),
	"7.3.5": (82, 67, 69),
	"7.3.6": (81, 68, 70),
	"7.3.7": (65, 69, 71),
	"7.4": (66, 70, 72),
	"8.1": (68, 72, 74),
	"8.2": (69, 73, 75),
	"8.2.1": (70, 74, 76),
	"8.2.2": (71, 75, 77),
	"8.2.3": (72, 76, 78),
	"8.2.4": (73, 77, 79),
	"8.2.5": (74, 78, 80),
	"8.3": (75, 79, 81),
	"8.3.1": (76, 80, 82),
	"8.3.2": (77, 81, 83),
	"8.3.3": (78, 82, 84),
	"8.3.4": (79, 83, 85),
	"9.1": (85, 85, 87),
	"9.1.1": (86, 86, 88),
	"9.1.2": (87, 87, 89),
	"9.1.3": (88, 88, 90),
	"9.1.4": (89, 89, 91),
	"9.1.5": (90, 90, 92),
	"9.1.6": (91, 91, 93),
	"9.1.7": (92, 92, 94),
	"9.1.8": (93, 93, 95),
	"9.1.9": (94, 94, 96),
	"9.1.10": (95, 95, 97),
	"9.1.11": (96, 96, 98),
	"9.1.12": (97, 97, 99),
	"9.1.13": (98, 98, 100),
	"9.1.14": (99, 99, 101),
	"9.1.15": (100, 100, 102),
	"9.1.16": (101, 101, 103),
	"9.1.17": (102, 102, 104),
	"9.2": (103, 103, 105),
	"10.1": (105, 105, 107),
	"10.2": (106, 106, 108),
	"10.3": (107, 107, 109),
	"11.1": (109, 109, 111),
	"11.1.1": (110, 110, 112),
	"11.1.2": (111, 111, 113),
	"11.1.3": (112, 112, 114),
	"11.1.4": (113, 113, 115),
	"11.2": (114, 114, 116),
	"11.3": (115, 115, 117),
	"12.1.1": (118, 118, 120),
	"12.2": (119, 119, 121),
	"12.3.1": (121, 121, 123),
	"12.3.2": (122, 122, 124),
	"12.3.3": (123, 123, 125),
	"12.3.4": (124, 124, 126),
	"12.3.5": (125, 125, 127),
	"12.3.6": (126, 126, 128),
	"12.3.7": (127, 127, 129),
	"12.3.8": (128, 128, 130),
	"12.3.9": (129, 129, 131),
	"12.3.10": (130, 130, 132),
	"12.3.11": (131, 131, 133),
	"12.3.12": (132, 132, 134),
	"12.3.13": (133, 133, 135),
	"12.3.14": (134, 134, 136),
	"12.3.15": (135, 135, 137),
	"12.3.16": (136, 136, 138),
	"12.3.17": (137, 137, 139),
	"13.1": (139, 139, 141),
	"13.2": (140, 140, 142),
	"13.2.1": (141, 141, 143),
	"13.2.2": (142, 142, 144),
	"13.3": (143, 143, 145),
	"13.3.1": (144, 144, 146),
	"13.3.2": (145, 145, 147),
	"13.3.3": (146, 146, 148),
	"13.4": (147, 147, 149),
	"13.4.1": (148, 148, 150),
	"13.5": (149, 149, 151),
	"13.6": (150, 150, 152),
	"14.1": (152, 152, 154),
	"14.2": (153, 153, 155),
	"14.3": (None, None, 156),
}


def case_references(package, case, eapi):
	if eapi not in ("7", "8", "9"):
		return
	name = case.partition("/")[0]
	sections = CASE_SECTIONS.get(package, {}).get(name, ())
	if not sections:
		return
	mode = case.split("/")[-1]
	if name == "TestPMSHomepage" and eapi == "9":
		sections = ("7.3", "8.1")
	if name == "TestPMSLiteralOptions":
		if mode in ("die", "pipeline"):
			sections = ("12.3.6",)
		elif mode == "quiet":
			sections = ("12.3.12", "12.3.13")
	if name == "TestPMSFetchRequests":
		if mode.startswith("named-"):
			sections = ("4.4.2", "7.3.2", "7.3.6")
		elif mode in ("implicit-rename", "mirror-failure", "all-fail"):
			sections = ("7.3.2",)
	if name == "TestPMSIdentityTransition" and mode in ("name", "chain"):
		sections += ("11.1.3",)
	elif name == "TestPMSPhaseVariables":
		if case.split("/")[2] in ("pkg_pretend", "pkg_setup", "pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm"):
			sections += ("11.1.2",)
		if mode == "prefix":
			sections += ("11.1.3",)
	elif name == "TestPMSEnvironmentCorpus":
		probe = case.split("/")[2]
		if probe in ("ordinary", "unset", "profile"):
			sections += ("5.3.2",)
		elif probe == "eclasses":
			sections += ("7.4", "10.1")
		elif probe == "external":
			sections += ("12.3.9",)
	elif name == "TestPMSPhaseBoundary":
		if mode in ("profile", "group", "unset"):
			sections += ("5.3.2",)
		elif mode == "restored":
			sections += ("11.2",)
	elif name == "TestPMSProfilePolicy":
		if mode.startswith(("owner-", "explicit-", "unknown-")):
			sections = ("5.2.2",)
		elif mode == "system":
			sections = ("5.2.6",)
		elif mode == "disabled":
			sections = ("5.2.10",)
		elif mode.startswith("remove-"):
			if mode.endswith(("-force", "-mask")):
				sections = ("5.2.5", "5.2.12")
			else:
				sections = ("5.2.5", "5.2.11" if mode == "remove-stable" else "5.2.10")
		elif eapi == "9":
			sections += ("5.2.11",)
	elif name == "TestPMSWorkerStartup":
		sections = {
			"metadata": ("7.3.1",), "phase": ("7.3.1",),
			"unset": ("5.3.2", "11.1"), "snapshot": ("11.1", "11.2"),
			"compat": ("6",), "batch": ("6", "11.2"), "split": ("6", "11.2"),
		}[mode]
	elif name in ("TestPMSInspectCache", "TestPMSSearchExpansion", "TestPMSSourceReadOrder", "TestPMSWorldEAPI") and eapi == "9":
		sections += ("14.3",)
	elif name == "TestPMSRecipeTree":
		if mode in ("implicit", "excluded", "empty-list"):
			sections = ("4.1", "4.4")
		elif mode in ("hidden", "missing-category"):
			sections = ("4.2",)
		elif mode in ("linked", "parent-link"):
			sections = ("4.1", "4.2", "4.3")
		elif mode in ("linked-policy", "master-list", "fallback", "unsupported", "unsupported-master", "unknown"):
			sections = ("4.4",)
	elif name == "TestPMSTreeReaders":
		if mode in ("empty", "excluded", "inherited", "unsupported"):
			sections += ("4.4",)
		if mode in ("cached", "cache-link", "stale"):
			sections += ("14.1",)
			if eapi == "9":
				sections += ("14.3",)
	elif name == "TestPMSCacheInheritance" and eapi == "9":
		sections += ("14.3",)
	elif name == "TestPMSMetadataInvariance":
		sections += {"description": ("7.2",), "homepage": ("7.3",), "inherited": ("7.4",), "phases": ("7.4",)}.get(mode, ())
	elif name == "TestPMSCacheInvariance":
		sections += {"legacy": ("14.2",), "inherited": ("10.2",), "cached": ("14.1",), "unknown": ("14.1",)}.get(mode, ())
		if eapi == "9" and mode in ("cached", "unknown"):
			sections += ("14.3",)
	elif name == "TestPMSCacheExpressions":
		sections += {
			"REQUIRED_USE": ("7.3.4",), "RESTRICT": ("7.3.6",), "PROPERTIES": ("7.3.5",),
			"SRC_URI": ("7.3.2",), "PDEPEND": ("8.3.3",), "BDEPEND": ("8.3.3",),
		}.get(mode, ("8.2",))
	elif name == "TestPMSLicenseFiles":
		sections += {"alternative": ("8.2.3",), "inactive": ("8.2.2",)}.get(mode, ())
	elif name == "TestPMSProperties" and mode != "live":
		sections += ("7.3.6",)
	elif name == "TestPMSImageBoundary" and mode == "empty":
		sections = ("13.1", "13.2.2")
	elif name == "TestPMSHeaderIdentity":
		sections += ({"defined": "2.2", "reserved": "2.3", "names": "3.1.9"}[mode],)
	elif name == "TestPMSIndexLengths":
		sections = ({
			"name": "3.1.2", "version": "3.2", "repository": "3.1.5", "combined": "3.1.5",
			"slot": "3.1.3", "keyword": "3.1.8", "license": "3.1.7",
		}[mode],)
	elif name == "TestPMSTreeNames":
		sections += {
			"category": ("3.1.1", "4.2"), "package": ("3.1.2", "4.3"),
			"repository": ("3.1.5", "4.4"), "support": (),
		}[mode]
	elif name == "TestPMSRepositoryIdentity":
		sections += {
			"invalid": ("4.4",), "categories": ("4.4",),
			"cached": ("4.6", "4.7.1"), "evaluated": ("4.6", "10.1"), "alias": ("4.6", "10.1"),
		}[mode]
	elif name == "TestPMSCacheDeclarations":
		sections += {
			"slot": ("3.1.3",), "use": ("3.1.4",), "license": ("3.1.7",), "keyword": ("3.1.8",), "valid": (),
		}[mode]
	elif name == "TestPMSDefaultBuild" and not case.endswith(("/batch", "/split")):
		phase = {"src_configure": "9.1.6", "src_compile": "9.1.7", "src_install": "9.1.9"}
		sections = (phase[case.split("/")[-1]], "9.1.17")
	elif name == "TestPMSBuildEnvironment" and mode not in ("categories", "language"):
		sections += ("12.1.1",)
		if mode == "prefix":
			sections += ("11.1.3",)
	elif name == "TestPMSListSemantics" and mode.startswith("use-"):
		sections = ("12.3.12",)
	elif name == "TestPMSVersionSemantics" and mode in ("ordering", "replacing"):
		sections += ("3.3",)
	elif name == "TestPMSInstallCommands":
		if mode == "destinations":
			sections = ("12.3.10", "12.3.17")
		elif mode.endswith("-prefix"):
			sections += ("11.1.3",)
		elif mode in ("terminal", "redirect"):
			sections += ("12.3.1",)
	elif name in ("TestPMSInstallDestinations", "TestPMSStaging") and case.endswith("/prefix"):
		sections += ("11.1.3",)
	elif name == "TestPMSStripPolicy" and not case.endswith(("/root", "/excluded")):
		sections += ("7.3.6",)
	elif name == "TestPMSEclassExports":
		sections = {
			"metadata": ("10.1", "10.2", "10.3"), "empty": ("10.1",),
			"batch": ("10.1", "10.3"), "split": ("10.1", "10.3"),
		}.get(case.split("/")[-1], sections)
	elif name == "TestPMSPackageChoices":
		if mode in ("weak", "strong", "pairs", "conditional"):
			sections += ("8.3.2",)
		if mode in ("pairs", "independent", "nested"):
			sections += ("8.2.1",)
		if mode in ("conditional", "independent"):
			sections += ("8.2.2",)
	elif name == "TestPMSUseChoices":
		sections += ({"any": "8.2.3", "exactly": "8.2.4", "at-most": "8.2.5"}[case.split("/")[-1]],)
	elif name == "TestPMSRecordedDeclarations":
		sections += {
			"required": ("7.3.4",), "empty": ("7.3.4",),
			"conditional": ("8.2.2",), "default": ("8.3.4",),
		}.get(case.split("/")[-1], ())
	elif name == "TestPMSRemovalAlternative":
		sections += {
			"independent": ("8.2.1",), "partial": ("8.2.1",),
			"blocked": ("8.2.1", "8.3.2"), "unblocked": ("8.2.1", "8.3.2"),
			"use": ("8.3.4",), "binding": ("8.3.3",),
		}.get(case.split("/")[-1], ())
	elif name == "TestPMSRemovalExecution" and case.endswith(("/switch", "/switch-prefix")):
		sections += ("8.2.3",)
		if case.endswith("/switch-prefix"):
			sections += ("11.1.3",)
	elif name == "TestPMSRemovalExecution" and case.endswith("/prefix"):
		sections += ("11.1.3",)
	elif name == "TestPMSRemovalExecution" and case.endswith("/early"):
		sections += ("8.3.2", "11.1.3")
	elif name == "TestPMSUnmergeChoices" and case.endswith(("/alternative", "/elf", "/retained")):
		sections += ("8.2.3",)
	elif name == "TestPMSUnmergeChoices" and case.endswith("/inactive"):
		sections += ("8.2.2",)
	elif name == "TestPMSJointRemoval" and not case.endswith("/explicit"):
		sections += ("8.3.2",)
	elif name == "TestPMSRemovalExecution" and case.endswith(("/blocker", "/joint", "/reverse-block")):
		sections += ("8.3.2",)
	elif name == "TestPMSDeparture":
		sections += {
			"alternative": ("8.2.3",), "partial": ("8.2.3",),
			"inactive": ("8.2.2",), "flags": ("8.2.2", "8.3.4"), "binding": ("8.3.3",),
		}.get(case.split("/")[-1], ())
	elif name == "TestPMSWorkingDirectory" and case.endswith("/after-test"):
		sections = ("9.1.1", "9.1.9")
	elif name == "TestPMSPhaseDirectories" and case.endswith("/fallback"):
		sections = ("9.1.1",)
	elif name == "TestPMSErrorCommands" and case.endswith(("/nonfatal", "/plain", "/outside", "/helper", "/xargs")):
		sections += ("12.3.1",)
	elif name == "TestPMSInstallFailures":
		sections += ("12.3.10",) if mode in ("into", "insinto", "exeinto", "docinto") else ("12.3.9",)
	elif name == "TestPMSOutput" and mode == "exit":
		sections += ("12.3.6",)
	elif name == "TestPMSOutput" and mode == "diagnostic":
		sections += ("6",)
	elif name == "TestPMSPipeline" and case.endswith("/wrapped"):
		sections += ("12.3.1",)
	elif name == "TestPMSPipeline" and case.endswith("/backport"):
		sections = ("10.1", "11.2")
	elif name == "TestPMSUnpackBehavior" and mode in ("nonfatal", "status", "mode-failure", "directory"):
		sections += ("12.3.1",)
	elif name == "TestPMSUnpackBehavior" and mode in ("readonly", "deb-state"):
		sections += ("12.3.17",)
	elif name == "TestPMSInstallDocs" and mode in ("doc-failure", "html-failure", "status"):
		sections += ("12.3.1",)
	elif name == "TestPMSInstallDocs" and mode == "default":
		sections += ("12.3.17",)
	elif name == "TestPMSEconfContext" and mode == "readonly":
		sections += ("12.3.17",)
	elif name == "TestPMSEconfContext" and mode in ("fatal-help", "fatal-run"):
		sections += ("12.3.1",)
	elif name == "TestPMSEmakeInvocation" and mode in ("nonfatal", "empty-make"):
		sections += ("12.3.1",)
	elif name == "TestPMSExternalCommands" and case.endswith("/fatal"):
		sections = ("12.3.1", "12.3.9")
	if eapi == "9":
		if name == "TestPMSRepositoryCache":
			sections += ("14.3",)
		elif name == "TestPMSProfileUSE":
			sections += ("5.2.11",)
	for section in sections:
		if section == "3.1.6" and eapi != "9":
			continue
		if section == "5.2.12" and eapi != "9":
			section = "5.2.11"
		anchor = ANCHORS[section][int(eapi) - 7]
		number = PMS78_NUMBERS.get(section, section) if eapi != "9" else section
		if eapi == "7":
			number = PMS7_NUMBERS.get(number, number)
		yield number, f"https://projects.gentoo.org/pms/{eapi}/pms.html#x1-{anchor}000{number}"
