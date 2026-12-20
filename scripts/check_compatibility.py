"""Run focused compatibility checks and require positive evidence for each case."""
import argparse
import json
import re
import subprocess
import sys

EAPIS = ("7", "8", "9")


def profile_cases(eapi):
	# Keep this manifest independent of the Gentooling generator. Dropping
	# a case from the imported corpus must be visible here.
	prefix = f"TestPMSProfileCorpus/{eapi}"
	names = ("USE", "USE_EXPAND", "USE_EXPAND_HIDDEN", "CONFIG_PROTECT", "CONFIG_PROTECT_MASK",
		"IUSE_IMPLICIT", "USE_EXPAND_IMPLICIT", "USE_EXPAND_UNPREFIXED", "ENV_UNSET")
	steps = ("append", "empty", "remove", "readd", "reset", "clear", "repeat", "remove-all", "early-minus", "self", "self-remove")
	return [
		*[f"{prefix}/{name}/{step}" for name in names for step in steps],
		*[f"{prefix}/self/{step}" for step in ("append", "repeat", "reset", "embedded")],
		*[f"{prefix}/ordinary/{step}" for step in ("replace", "empty", "literal", "reference", "values")],
		*[f"{prefix}/groups/{step}" for step in ("prefixed", "unprefixed", "late", "reclassified", "both", "self")],
	]


def header_cases(eapi):
	# Count each case independently of the generator in Gentooling.
	return [f"TestPMSEAPIHeaders/{eapi}/{mode}" for mode in (
		"bare", "single", "double", "first", "empty", "quoted-empty", "absent", "late",
		"unbalanced", "continuation", "suffix", "semicolon", "extra", "crlf", "whitespace",
		"expansion", "nonascii", "zero", "leading-zero", "leading-plus", "future", "fraction", "opaque", "huge")]


def worker_cases(eapi):
	banned = ["dohard", "dosed", "einstall", "dohtml", "dolib", "libopts"]
	if eapi != "7":
		banned.extend(["useq", "hasv", "hasq"])
	if eapi == "9":
		banned.extend(["assert", "domo"])
	return [
		f"TestSupportedEAPIDefaultAndLifecycleMatrix/EAPI-{eapi}",
		f"TestBashWorkerElogInCommandSubstitution/EAPI-{eapi}",
		*[f"TestPMSOutput/{eapi}/{case}" for case in (
			"phase", "global", "metadata", "ifs", "escapes", "partial", "stop", "nul",
			"decimal", "failure", "redirect", "diagnostic", "marker", "exit",
		)],
		f"TestPMSCommandStatus/{eapi}",
		*[f"TestPMSNonfatalInvocation/{eapi}/{case}" for case in ("function", "external", "leading-dash")],
		*[f"TestPMSWorkerStartup/{eapi}/{case}" for case in (
			"metadata", "phase", "unset", "snapshot", "compat", "batch", "split",
		)],
		*[f"TestPMSShell/{eapi}/{case}" for case in ("version", "compat", "glob", "umask")],
		*[f"TestPMSBuildEnvironment/{eapi}/{case}" for case in (
			"native", "prefix", "installed", "locale", "categories", "language",
		)],
		*[f"TestPMSSystemCommands/{eapi}/{case}" for case in ("builtins", "sed", "patch", "find-xargs")],
		*[f"TestPMSWorkerNamespace/{eapi}/{case}" for case in (
			"marker_payload_class_message_part", "line", "sequence", "s_ch_code_escaped",
		)],
		*[f"TestPMSHelperNamespace/{eapi}/{case}" for case in ("use", "list", "query", "status")],
		f"TestPMSConfigConsole/{eapi}",
		*[f"TestPMSLiteralOptions/{eapi}/{case}" for case in ("die", "data", "doc", "link", "manual", "quiet")],
		*(["TestPMSLiteralOptions/9/pipeline"] if eapi == "9" else []),
		f"TestPMSDefaultPrepare/{eapi}",
		*[f"TestPMSDefaultBuild/{eapi}/{case}" for case in (
			"batch", "split", "src_configure", "src_compile", "src_install",
		)],
		*[f"TestPMSUnpack/{eapi}/{case}" for case in (
			"paths", "permissions", "formats", "ar", "deb-fallback", "legacy", "corrupt",
		)],
		*[f"TestPMSUnpackBehavior/{eapi}/{mode}" for mode in (
			"readonly", "nonfatal", "order", "unknown", "unknown-path", "status", "link",
			"mode-failure", "directory", "deb-state",
		)],
		*[f"TestPMSInstallDocs/{eapi}/{mode}" for mode in (
			"default", "declared", "empty", "array", "scalar", "status", "doc-failure", "html-failure",
		)],
		f"TestPMSDebugOutput/{eapi}",
		f"TestPMSEconfOptions/{eapi}",
		*[f"TestPMSEconfLayout/{eapi}/{mode}" for mode in ("native", "prefix", "cross")],
		*[f"TestPMSEconfContext/{eapi}/{mode}" for mode in (
			"case", "readonly", "abi", "no-help-options", "static", "fatal-help", "fatal-run",
		)],
		*[f"TestPMSEmakeInvocation/{eapi}/{mode}" for mode in (
			"program", "multiline", "override", "nonfatal", "empty-make",
		)],
		*[f"TestPMSLibdirLookup/{eapi}/{mode}" for mode in ("unset", "empty", "missing", "blank", "nested")],
		f"TestPMSDebugCommands/{eapi}",
		f"TestPMSEdo/{eapi}",
		*(["TestPMSEdo/9/fatal"] if eapi == "9" else []),
		f"TestPMSVariableTable/{eapi}",
		f"TestPMSDefaultTestTarget/{eapi}",
		*[f"TestPMSWorkingDirectory/{eapi}/{case}" for case in (
			"default", "file", "present", "present-custom", "archive", "custom", "inherited",
			"unpack", "prepare", "configure", "compile", "later", "after-test")],
		f"TestPMSPhaseDirectories/{eapi}",
		f"TestPMSPhaseDirectories/{eapi}/fallback",
		f"TestPMSUserPatchLocation/{eapi}",
		f"TestPMSPatchDirectory/{eapi}",
		*[f"TestPMSPatchOperands/{eapi}/{case}" for case in ("separator", "ordinary", "mixed", "none", "empty", "stop")],
		*[f"TestPMSLibraryDestination/{eapi}/{case}" for case in (
			"override", "blank", "configured", "fallback", "active", "default", "unset", "empty-abi", "empty-map")],
		*[f"TestPMSPatchFailure/{eapi}/{case}" for case in ("direct", "user", "recover", "empty")],
		*[f"TestPMSSandboxCommands/{eapi}/{case}" for case in (
			"read-control", "write-control", "addread", "addwrite", "addpredict", "adddeny",
		)],
		*[f"TestPMSErrorCommands/{eapi}/{case}" for case in (
			"direct", "plain", "outside", "subshell", "capture", "nested", "pipe", "process",
			"helper", "xargs", "metadata", "nonfatal",
		)],
		*[f"TestPMSPipeline/{eapi}/{case}" for case in (
			("last", "spacing", "success", "single") if eapi == "9" else
			("unavailable", "backport", "assert", "wrapped")
		)],
		*[f"TestPMSExternalCommands/{eapi}/{mode}" for mode in ("batch", "split", "fatal")],
		*[f"TestPMSInstallFailures/{eapi}/{helper}" for helper in (
			"dobin", "doconfd", "dodir", "dodoc", "doenvd", "doexe", "doheader", "doinfo", "doinitd", "doins",
			"dolib.a", "dolib.so", "doman", "dosbin", "dosym", "fowners", "fperms", "keepdir",
			"newbin", "newconfd", "newdoc", "newenvd", "newexe", "newheader", "newinitd", "newins",
			"newlib.a", "newlib.so", "newman", "newsbin", "into", "insinto", "exeinto", "docinto",
		)],
		*([f"TestPMSInstallFailures/{eapi}/domo"] if eapi != "9" else []),
		f"TestPMSMetadataInheritance/{eapi}",
		*[f"TestPMSProperties/{eapi}/{mode}" for mode in ("live", "restricted", "privileged", "inactive", "partial", "both", "all")],
		*[f"TestPMSPhaseRequiredUse/{eapi}/{case}" for case in (
			"pkg_pretend", "pkg_nofetch", "pkg_setup", "pkg_preinst", "batch", "inherited",
			"inactive", "malformed", "restored", "valid", "metadata", "direct", "wrapped",
		)],
		f"TestPMSMagicEclassVariables/{eapi}",
		f"TestPMSDirectEnvironmentUnset/{eapi}",
		*[f"TestPMSPhaseBoundary/{eapi}/{case}" for case in (
			"empty-a", "destinations", "restored", "special", "profile", "group", "unset")],
		*[f"TestPMSPhaseVariables/{eapi}/{phase}/{mode}"
			for phase in ("global", "pkg_pretend", "pkg_setup", "pkg_nofetch", "src_unpack",
				"src_prepare", "src_configure", "src_compile", "src_test", "src_install",
				"pkg_preinst", "pkg_postinst", "pkg_prerm", "pkg_postrm", "pkg_info", "pkg_config")
			for mode in ("native", "prefix")],
		*[f"TestPMSResumedVariables/{eapi}/{mode}" for mode in ("empty", "ordered")],
		*[f"TestPMSEnvironmentCorpus/{eapi}/{case}/{mode}"
			for case in ("ordinary", "unset", "forbidden", "profile", "identity", "roots", "eclasses", "external")
			for mode in ("batch", "split")],
		*[f"TestPMSEclassExports/{eapi}/{case}" for case in (
			"metadata", "batch", "split", "outside", "unknown", "missing", "empty",
		)],
		f"TestPMSMultilineState/{eapi}",
		*[f"TestPMSPackageState/{eapi}/{mode}" for mode in ("batch", "split")],
		f"TestPMSProfileRestoredEnvironment/{eapi}",
		*[f"TestPMSLifecycleEnvironment/{eapi}/{mode}" for mode in ("source", "binary", "buildonly", "unmerge", "replaced")],
		*[f"TestPMSProfilePhaseEnvironment/{eapi}/{mode}" for mode in ("batch", "split")],
		*[f"TestPMSListSemantics/{eapi}/{case}" for case in (
			"global", "literal", "case", "use-case", "use-space", "use-change",
		)],
		*[f"TestPMSVersionSemantics/{eapi}/{case}" for case in (
			"global", "empty", "separators", "decimal", "ordering",
		)],
		*(["TestPMSVersionSemantics/9/replacing"] if eapi == "9" else []),
		f"TestPMSUseAndListHelpers/{eapi}",
		f"TestPMSUseQueryDomain/{eapi}",
		f"TestPMSQueryDomains/{eapi}",
		*[f"TestPMSInstallPayload/{eapi}/{mode}" for mode in ("native", "prefix")],
		*[f"TestPMSImageCommands/{eapi}/{case}" for case in ("attributes", "boundary", "traversal", "nofollow", "case", "staging", "defaults")],
		*[f"TestPMSInstallCommands/{eapi}/{case}" for case in (
			"data", "data-prefix", "library", "library-prefix", "manual", "manual-prefix",
			"relative", "relative-prefix", "stdin", "terminal", "destinations", "redirect",
		)],
		*[f"TestPMSInstallDestinations/{eapi}/{case}" for case in ("ordinary", "prefix", "arity")],
		*[f"TestPMSStaging/{eapi}/{case}" for case in (
			"docompress", "dostrip", "root", "prefix", "empty", "aliases", "outside", "compressed",
		)],
		*[f"TestPMSStripPolicy/{eapi}/{case}" for case in (
			"active", "inactive", "nested", "opt-in", "metadata", "nostrip", "root", "excluded", "overlap",
		)],
		*[f"TestPMSCompressedMtime/{eapi}/{tool}" for tool in ("gzip", "xz", "bzip2", "zstd")],
		f"TestPMSVersionHelpers/{eapi}",
		*[f"TestPMSVersionNamespace/{eapi}/{case}" for case in ("compare", "fields", "components")],
		*(["TestPMSVersionNamespace/9/replacing"] if eapi == "9" else []),
		f"TestPMSRootNormalization/{eapi}",
		*[f"TestPMSBannedCommands/{eapi}/{name}" for name in banned + ["global-substitution"]],
	]


CHECKS = {
	"pms": {
		"cmd/arise-pms-adapter": [f"TestPMSProfilePolicy/{api}/{mode}" for api in EAPIS
			for mode in ("owner-seven", "owner-eight", "owner-nine", "explicit-eight", "explicit-nine",
				"unknown-parent", "unknown-owner", "unknown-leaf", "system", "disabled", "stable",
				"testing", "also-testing", "foreign-testing", "foreign-stable", "unlisted", "all-testing", "unrestricted",
				"remove-line", "remove-readd", "remove-distinct", "remove-mask", "remove-force",
				"remove-stable-mask", "remove-stable-force", *(("remove-stable",) if api == "9" else ()))],
		"internal/eapi": ["TestPMSEAPIIdentity", "TestPMSEAPIComparisons", *[f"TestPMSTableCapabilities/{api}" for api in EAPIS]],
		"internal/eclass": ["TestPMSEclassNames"],
		"internal/ebuild": [*[case for api in EAPIS for case in header_cases(api)],
			"TestPMSIdentityExpansion", "TestPMSEAPIHeader", "TestLowercaseEapiIsAnOrdinaryVariable"],
		"internal/metadata": ["TestParseCacheEntryPreservesFutureEAPIAndFields", *[f"TestPMSCacheInheritance/{api}" for api in EAPIS], "TestPMSMD5Dict", "TestPMSCacheNames", "TestPMSSlotNames", *[f"TestPMSHomepageCache/{api}" for api in EAPIS]],
		"internal/ingest": [*[f"TestPMSIndexEAPI/{api}/{mode}" for api in EAPIS for mode in ("exact", "versions", "scan", "secondary", "legacy", "replace")],
			*[f"TestPMSIndexLengths/{api}/{field}" for api in EAPIS for field in ("name", "version", "repository", "slot", "keyword", "license", "combined")],
			"TestPMSUniqueVersions", *[f"TestPMSVersionIdentity/{api}" for api in EAPIS]],
		"internal/moveinst": ["TestPMSUnknownMoveEAPI", "TestPMSRejectInvalidUpdates", "TestPMSUpdateFiles/0",
			*[f"TestPMSUpdateFiles/{eapi}" for eapi in EAPIS],
			*[f"TestPMSTreeUpdates/{api}" for api in ("0", *EAPIS)],
			*[f"TestPMSVersionedSlotMoves/{eapi}" for eapi in EAPIS]],
		"internal/worldmaint": ["TestPMSOrderedWorldMoves", *[f"TestPMSWorldEAPI/{api}" for api in EAPIS]],
		"internal/packagequery": [f"TestPMSOfflineEAPI/{api}/{mode}" for api in EAPIS for mode in ("owner", "list", "which", "exact", "iuse")],
		"internal/walker": [*[f"TestPMSSourceReadOrder/{api}" for api in EAPIS],
			"TestPMSRepositoryCategories", "TestPMSRepositoryNonPackages", "TestPMSRepositoryLinkFailure",
			*[f"TestPMSRepositoryIdentity/{api}/{mode}" for api in EAPIS for mode in ("categories", "cached", "evaluated", "alias", "invalid")],
			*[f"TestPMSMasterIdentity/{api}/{mode}" for api in EAPIS for mode in ("ambiguous", "symlink", "alias")],
			*[f"TestPMSTreeNames/{api}/{mode}" for api in EAPIS for mode in ("category", "repository", "package", "support")],
			*[f"TestPMSCacheDeclarations/{api}/{mode}" for api in EAPIS for mode in ("slot", "use", "keyword", "license", "valid")],
			*[f"TestPMSCacheExpressions/{api}/{field}" for api in EAPIS for field in (
				"BDEPEND", "DEPEND", "RDEPEND", "PDEPEND", "IDEPEND", "REQUIRED_USE", "PROPERTIES", "RESTRICT", "SRC_URI", "valid")],
			*[f"TestPMSCacheInvariance/{api}/{mode}" for api in EAPIS for mode in ("unset", "empty", "inherited", "legacy", "cached", "unknown")],
			*[f"TestPMSHeaderIdentity/{api}/{mode}" for api in EAPIS for mode in ("defined", "reserved", "names")],
			*[f"{case}/{eapi}" for case in ("TestPMSRepositoryCache", "TestPMSRepositoryProfileEAPI", "TestPMSRepositoryLayout") for eapi in EAPIS]],
		"internal/distfiles": ["TestPMSSourceGroups", "TestPMSDistfileNames"],
		"internal/fetch": ["TestPMSFlatFilename/7", "TestSelectiveFetchDoesNotLeakPermission", "TestFailedOverrideDoesNotTryRestrictedFallback",
			*[f"TestPMSNamedMirrors/{eapi}/{mode}" for eapi in EAPIS
				for mode in ("root", "path", "mixed", "gentoo", "missing", "restricted", "long")],
			*[f"TestPMSFetchRestrictions/{eapi}" for eapi in EAPIS],
			*[f"TestPMSFTP/{eapi}/{mode}" for eapi in EAPIS for mode in ("epsv", "pasv", "abort")]],
		"cmd/arise": ["TestSearchUpgradeRequiredUse", "TestSearchUpgradeMarkerUsesHostPolicy/explicit_stable_before_unlisted",
			*[f"TestPMSDoctorAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSUpgradeAssertions/{api}" for api in EAPIS],
			*[f"TestPMSIndexBoundary/{api}" for api in EAPIS],
			*[f"TestPMSIndexSnapshotNames/{api}" for api in EAPIS],
			*[f"TestPMSInstalledListEAPI/{api}" for api in EAPIS],
			*[f"TestPMSPreservedSlotEAPI/{api}" for api in EAPIS],
			"TestPMSBuildRootDrift", "TestPMSBuildRootConfig",
			*[f"TestPMSPlanEffectiveUse/{eapi}/{case}" for eapi in EAPIS for case in ("profile", "installed", "empty", "legacy")],
			*[f"TestPMSRemovalTool/{api}/{state}" for api in ("8", "9") for state in ("absent", "present")],
			*[f"TestPMSStandaloneHooks/{eapi}/{kind}" for eapi in EAPIS for kind in ("arise", "portage", "prefix")],
			*[f"TestPMSUninstallOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSConfigPrompt/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBuildRootAudit/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBuildRootPlanning/{eapi}" for eapi in EAPIS],
			*[f"TestPMSUseDescriptions/{eapi}/{mode}" for eapi in EAPIS
				for mode in ("scope", "fallback", "batch", "invalid", "malformed", "links")],
			*[f"TestPMSInfoGlobalUse/{eapi}/{layout}" for eapi in EAPIS for layout in ("merged", "split")],
			*[f"TestPMSLicensePaths/{eapi}/{mode}" for eapi in EAPIS
				for mode in ("inherit", "override", "links", "invalid", "missing", "empty", "directory", "dangling", "fifo", "escape")],
			*[f"TestPMSProfileCatalogAliases/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileCatalog/{eapi}/{mode}" for eapi in EAPIS
				for mode in ("selected", "missing", "dangling", "invalid", "malformed", "escape")],
			*[f"TestPMSProfileDeprecation/{eapi}" for eapi in EAPIS], "TestPMSInfoAssets", "TestPMSInfoInvalidList", *[f"TestPMSInfoPackages/{eapi}" for eapi in EAPIS],
			*[f"TestPMSFetchRequests/{api}/{mode}" for api in EAPIS for mode in (
				"use-on", "use-off", "arch-restrict", "full-uri", "implicit-rename", "named-rename", "named-fallback",
				"mirror-failure", "all-fail", "manual", "verified", "selective-fetch", "selective-mirror", "inactive-exception")],
			*[f"TestPMSFetchTargetArch/{api}" for api in EAPIS],
			"TestPMSInheritedMirrors", *[f"TestPMSFetchOnlyPolicy/{eapi}" for eapi in EAPIS],
			*[f"TestPMSFetchOnlyNofetch/{eapi}" for eapi in EAPIS]],
		"internal/depstring": ["TestRecordedAtomFeatures", *[f"TestPMSAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSGroupSyntax/{api}" for api in EAPIS], "TestValidatePackageDependenciesEnforcesEAPIAtomFeatures", "TestRequiredUseData", "TestBuiltRequiredUse", "TestInactiveDependencyChoice", "TestPMSVersionedChoices"],
		"internal/atom": ["TestPMSNameBoundaries", "TestPMSUnboundedVersions", "TestPMSVersionWildcards", "TestPMSVersionSyntaxAndSuffixOrder", "TestPMSUseDependencyRequirements"],
		"internal/portage": ["TestPMSConfigNames", "TestPMSKeywordPolicy", "TestPMSKeywordLongRevision", "TestPMSRepoNames", "TestPMSProfileOrder", "TestPMSProfileExpansionBound", "TestPMSStableKeywords", "TestPMSProfileEAPI", "TestPMSProfilePrecedence",
			"TestPMSKeywordVersionComponents", "TestPMSPolicyVersionComponents", "TestPMSInvalidSystemEntries",
			"TestProfileListComposition",
			*[f"TestPMSProfileLists/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPackageRuleRemoval/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMaskExplanation/{eapi}" for eapi in EAPIS],
			*[f"TestPMSUnselectedProfile/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileIncrementalGroups/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileSelfReference/{api}" for api in EAPIS],
			*[f"TestPMSProfileStacking/{eapi}" for eapi in EAPIS],
			*[case for eapi in EAPIS for case in profile_cases(eapi)],
			*[f"TestPMSProfileLogicalLines/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileRestrictionConflicts/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileDecisionTable/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileVariables/{eapi}" for eapi in EAPIS],
			"TestProfileFilesRejectUnsafeInputs",
			"TestProfileSelectorsRejectSymlinkEscapesAndAmbiguousNames", "TestInspectProfileRejectsInvalidEvidence",
			*[f"TestPMSProfileRoot/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileLinks/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileDirectories/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProfileUSE/{eapi}" for eapi in EAPIS]],
		"internal/search": [*[f"TestPMSBestVisibleSearch/{eapi}" for eapi in EAPIS],
			*[f"TestPMSSearchExpansion/{api}" for api in EAPIS],
			*[f"TestPMSInstalledSearchEAPI/{api}" for api in EAPIS],
			"TestWorldFilterRespectsPackageBoundaries", "TestSetSearchFailures", "TestSetInstalledMetadata",
			*[f"TestPMSProfileSetSearch/{eapi}" for eapi in EAPIS]],
		"internal/graph": ["TestPMSUnknownGraphEAPI", "TestPMSInstalledEffectiveIUSE", *[f"TestPMSHomepage/{api}/{mode}" for api in EAPIS for mode in ("index", "snapshot")]],
		"internal/planadapter": ["TestPMSExternalMutation", "TestSlotMoveReverseDependency",
			*[f"TestPMSRecordedDeclarations/{eapi}/{case}" for eapi in EAPIS for case in ("required", "conditional", "default", "empty", "commit")],
			*[f"TestPMSUseReplay/{api}/{mode}" for api in EAPIS for mode in ("install", "nodeps", "build-only")],
			*[f"TestPMSUseChoices/{eapi}/{case}" for eapi in EAPIS for case in ("any", "exactly", "at-most")],
			*[f"TestPMSConditionalAlternative/{eapi}/{case}" for eapi in EAPIS for case in ("nested", "negated", "inactive", "incomplete", "nested-any", "all", "all-negated", "all-active", "all-nested-any", "all-disabled")],
			*[f"TestPMSPackageChoices/{api}/{case}" for api in EAPIS for case in ("weak", "strong", "pairs", "nested", "conditional", "independent")],
			*[f"TestPMS{kind}/{api}" for api in EAPIS for kind in ("SlotRanking", "RetiringSlots", "BindingSchedules")],
			*[f"TestPMSPostBatch/{api}" for api in EAPIS],
			*[f"TestPMSUsableProvider/{api}" for api in EAPIS],
			*[f"TestPMSSlotBarrier/{api}" for api in EAPIS],
			*[f"TestPMSProviderFlags/{api}" for api in EAPIS],
			*[f"TestPMSBlockCorpus/{eapi}/{case}" for eapi in EAPIS for case in (
				"weak-self", "strong-self", "other-slot", "weak-upgrade", "strong-upgrade", "no-successor",
				"choice", "nested-choice", "satisfied", "weak-build", "strong-build", "strong-host",
				"weak-runtime", "strong-runtime", "strong-install") if case != "strong-install" or eapi != "7"],
			*[f"TestPMSFreezeBlocker/{eapi}" for eapi in EAPIS],
			*[f"TestPMSJointRemoval/{eapi}/{kind}" for eapi in EAPIS for kind in ("explicit", "merge", "build", "split", "chain")],
			*[f"TestPMSInheritedRemoval/{eapi}" for eapi in EAPIS],
			*[f"TestPMSUnmergePermutations/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRemovalAlternative/{eapi}/{case}" for eapi in EAPIS
				for case in ("same-slot", "independent", "unblocked", "blocked", "transitive", "overlap", "partial", "binding", "use", "cycle", "self")],
			*[f"TestPMSUpgradePermutations/{eapi}" for eapi in EAPIS],
			*[f"TestPMSReplacementBlock/{eapi}" for eapi in EAPIS],
			*[f"TestPMSDepartingBlock/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMixedDeparture/{eapi}/{pkg}" for eapi in EAPIS for pkg in ("client", "lib")],
			*[f"TestPMSSlotMove/{eapi}" for eapi in EAPIS]],
		"internal/oplock": ["TestPMSPhaseParentCreation", "TestPMSPhaseDependencies", "TestPMSPhaseMissingDependencies", "TestPMSChangedPhaseRoot", *[f"TestPMSPhaseLock/{mode}" for mode in ("install", "build", "hook")]],
		"internal/executor": ["TestExecuteConcurrentRealBuildsOverlapAndCommitValidTransactions",
			*[f"TestPMSLicenseFiles/{api}/{mode}" for api in EAPIS for mode in ("alternative", "inactive", "inherited", "changed")],
			*[f"TestPMSFrozenDeclarations/{api}/{field}" for api in EAPIS for field in (
				"DEPEND", "RDEPEND", "BDEPEND", "PDEPEND", "SLOT", "RESTRICT", "PROPERTIES", "REQUIRED_USE",
				"LICENSE", "IUSE", "KEYWORDS", "SRC_URI", "IDEPEND", "build", "valid") if api != "7" or field != "IDEPEND"],
			*[f"TestExecuteRealSourceAndBinaryUpgradeIntoDisposableRoot/{kind}/jobs={jobs}" for kind in ("source", "binary") for jobs in (1, 2)],
			*[f"TestPMSConcurrentInstalls/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBlockExecution/{eapi}/{case}" for eapi in EAPIS
				for case in ("weak", "strong", "failed-upgrade", "upgrade")],
			*[f"TestPMSBlockPhases/{eapi}" for eapi in EAPIS]],
		"internal/vdbrepair": [*[f"TestPMSRepairAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSRepairHeader/{api}" for api in EAPIS]],
		"internal/audit": [f"TestPMSCleanerEAPI/{api}" for api in EAPIS],
		"internal/preserved": [f"TestPMSLinkageEAPI/{api}" for api in EAPIS],
		"internal/recoveryset": [f"TestPMSRecoveryEAPI/{api}" for api in EAPIS],
		"internal/installedquery": [*[f"TestPMSQueryReadOrder/{api}" for api in EAPIS],
			"TestPMSUnknownInstalledEAPI", "TestPMSInstalledImplicitFlags", "TestPMSInstalledVersionComponents",
			"TestMatchAndBestHonorVersionsSlotsRepositoriesAndUse"],
		"internal/repositoryquery": [*[f"TestPMSVisibleRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinaryUseIndex/{api}" for api in EAPIS],
			*[f"TestPMSDiagnosticIdentity/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRepositoryMaskSelection/{eapi}/{mode}" for eapi in EAPIS for mode in ("detached", "user", "active", "profile", "unmasked")],
			*[f"TestPMSMixedProfiles/{eapi}" for eapi in EAPIS],
			"TestPMSVisibleImplicitFlags", "TestPMSUnknownRepositoryEAPI", "TestPMSLegacyBinaryMetadata", "TestPMSBinaryVersionComponents", "TestPMSSourceVersionComponents"],
		"internal/integration/retry": [f"TestPMSInterruptedUpgrade/{api}/{phase}" for api in EAPIS for phase in (
			"pkg_pretend", "pkg_setup", "src_unpack", "src_prepare", "src_configure", "src_compile",
			"src_test", "src_install", "pkg_preinst", "pkg_prerm", "pkg_postrm", "pkg_postinst")],
		"internal/integration": [*[f"TestPMSPhaseExecution/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMetadataCorpus/{api}/{mode}" for api in EAPIS for mode in ("unset", "empty", "explicit")],
			*[f"TestPMSBuildAvailability/{api}" for api in EAPIS],
			*[f"TestPMSRecipeTree/{api}/{case}" for api in EAPIS for case in (
				"ordinary", "linked", "parent-link", "linked-policy", "implicit", "excluded", "empty-list",
				"hidden", "missing-category", "misnamed", "empty-package", "missing-package", "dangling",
				"master-list", "fallback", "unsupported", "unsupported-master", "unknown")],
			*[f"TestPMSMountedRepository/{api}/{case}" for api in EAPIS for case in (
				"sibling", "source", "absolute", "cache", "eclass", "categories", "unsupported", "missing-master")],
			*[f"TestPMSTreeReaders/{api}/{case}" for api in EAPIS for case in (
				"fresh", "implicit", "cached", "empty", "misnamed", "directory", "source-link", "cache-link",
				"excluded", "inherited", "unsupported", "stale", "dangling", "missing", "file", "restored", "parent-link")],
			*[f"TestPMSBatchExecution/{api}/{case}" for api in EAPIS for case in ("upgrade", "downgrade-prefix")],
			*[f"TestPMSRemovalExecution/{eapi}/{case}" for eapi in EAPIS for case in ("native", "prefix", "blocker", "joint", "early", "switch", "switch-prefix", "reverse-block")]],
		"internal/planvalidate": ["TestPMSUnknownPlanEAPI", "TestPMSRevisionConstraint", "TestUseDependencyConditionalsDefaultsAndEquality", "TestPMSInactiveSlotBinding", "TestRequiredUseCardinalityAndConditionals", "TestWeakSelfBlockInIndependentRoot",
			*[f"TestPMSUseDependencyCorpus/{api}" for api in EAPIS],
			*[f"TestPMSDependencyFlagDomain/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRemovalAvailability/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPlanAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSArchiveGrammar/{api}" for api in EAPIS],
			*[f"TestPMSUseRecovery/{api}" for api in EAPIS],
			*[f"TestPMSBindingRoots/{api}" for api in EAPIS],
			*[f"TestPMSPredictedSlotBinding/{api}" for api in EAPIS],
			*[f"TestPMSPhaseAvailability/{eapi}/{field}" for eapi in EAPIS
				for field in ("DEPEND", "BDEPEND", "IDEPEND", "RDEPEND", "PDEPEND") if eapi != "7" or field != "IDEPEND"],
			*[f"TestPMSFrozenLicense/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPhaseAlternatives/{eapi}" for eapi in EAPIS],
			*[f"TestPMSStrongBlockTransition/{eapi}" for eapi in EAPIS],
			*[f"TestPMSWeakSelfBlock/{eapi}" for eapi in EAPIS]],
		"internal/imagepolicy": ["TestPMSBuildOwnership", "TestPMSImageEAPI"],
		"internal/packageinspect": [f"TestPMSInspect{kind}/{api}" for api in EAPIS for kind in ("EAPI", "Cache", "IUSE", "RequiredUse", "AtomGrammar")],
		"internal/vdb": [*[f"TestPMSRemovalMetadata/{eapi}" for eapi in EAPIS],
			*[f"TestPMSInventoryNames/{eapi}" for eapi in EAPIS],
			*[f"TestPMSInstalledNames/{eapi}" for eapi in EAPIS],
			*[f"TestPMSInventoryEAPIDamagedFields/{eapi}" for eapi in EAPIS],
			"TestPMSInventoryEAPI", "TestReadEAPIPreservesIdentifier", "TestReadEAPIRejectsSpecialFiles"],
		"internal/binpkg": ["TestPMSRecoveryLegacyEAPI",
			*[f"TestPMSMissingBinaryEAPI/{api}" for api in EAPIS],
			*[f"TestPMSRecoveryIdentity/{api}" for api in EAPIS],
			*[f"TestPMSExtractionEAPI/{api}/{format_name}" for api in EAPIS for format_name in ("legacy", "standard")],
			"TestPMSArchiveCreationEAPI", "TestPMSArchiveEAPI", "TestPMSCaptureEAPI", "TestPMSUnknownBinaryEAPI", *[f"TestPMSBinaryImage/{eapi}" for eapi in EAPIS]],
		"internal/merge": [*[f"TestPMSMergeAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSMergeRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSUnknownOwner/{api}" for api in EAPIS],
			*[f"TestPMSMutationEAPI/{op}" for op in ("install", "replace", "remove")],
			"TestPropertyConfigProtectNormalizesEntriesAndRequiresPathBoundaries",
			"TestTransactionalMergeConfigProtectUsesNextCounter", "TestLiveSymlinkCollisionUsesInstalledTarget",
			*[f"TestPMSProtection/{eapi}/{target}" for eapi in EAPIS for target in ("native", "prefix")],
			*[f"TestPMSPendingConfiguration/{eapi}" for eapi in EAPIS],
			*[f"TestPMSDirectoryAlias/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProtectedConfigLink/{eapi}" for eapi in EAPIS],
			*[f"TestPMSImageBoundary/{api}/{mode}" for api in EAPIS for mode in ("empty", "fifo", "socket", "prefix")],
			*[f"TestPMSHardlink/{api}" for api in EAPIS],
			*[f"TestPMSMerge/{eapi}" for eapi in EAPIS]],
		"internal/phaseproto": ["TestRequestRejectsUnsupportedEAPIAndRelativeEclassDirectory", "TestBashWorkerRejectsEAPIMismatchAfterSource",
			*[f"TestPMSInvalidProfileGroup/{group}" for group in ("USE_EXPAND", "USE_EXPAND_IMPLICIT", "USE_EXPAND_UNPREFIXED")],
			# These run the Go controller with /bin/bash or inspect events
			# directly. PATH-based alternate Bash trials use worker_cases.
			*[f"TestPMSEAPIEvent/{api}" for api in EAPIS],
			*[f"TestPMSWorkerEAPI/{api}/{case}" for api in EAPIS for case in (
				"valid", "future", "changed", "missing", "reassigned", "unset", "eclass")],
			*[case for eapi in EAPIS for case in worker_cases(eapi)]],
		"internal/rebuild": [*[f"TestPMSQueryEAPI/{api}" for api in EAPIS],
			*[f"TestInteractiveSourcePreflight/{api}/{mode}" for api in EAPIS for mode in ("none", "inactive", "active", "always")],
			*[f"TestInteractiveInstalledConfig/{api}" for api in EAPIS],
			*[f"TestPMSPrefixConfigReset/{api}" for api in EAPIS],
			*[f"TestPMSDirectMerge/{api}" for api in EAPIS],
			"TestPMSPredecessorEAPI", "TestPMSPreflightQueryDomains", "TestBuiltSlotOperatorBindings", "TestFetchPolicyEAPIChange",
			"TestPMSQueuedSourceCancellation", "TestPMSSetupDrift",
			"TestPMSBuildRootRecheck", *[f"TestPMSCrossRootExclusion/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPhaseExclusivity/{eapi}" for eapi in EAPIS],
			*[f"TestPMSConfigDependencies/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRevisionIdentity/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRestrictedSourcePhase/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMetadataInvariance/{api}/{mode}" for api in EAPIS for mode in ("runtime", "properties", "clear", "flags", "description", "homepage", "inherited", "phases", "stable")],
			*[f"TestPMSPrivilegedTests/{api}" for api in EAPIS],
			*[f"TestPMSBuildRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSReplacementRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSLegacyPostrm/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinaryRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinaryStartup/{eapi}" for eapi in EAPIS],
			*[f"TestPMSIdentityTransition/{api}/{mode}/{move}" for api in EAPIS
				for mode in ("source", "binary") for move in ("category", "name", "chain")],
			*[f"TestPMSArchitectureBinding/{api}" for api in EAPIS],
			*[f"TestPMSArchitecturePolicy/{api}/{mode}" for api in EAPIS for mode in ("allowed", "restricted")],
			*[f"TestPMSSavedProfile/{eapi}/{mode}" for eapi in EAPIS for mode in ("source", "binary")],
			*[f"TestPMSInstalledState/{eapi}/{mode}" for eapi in EAPIS for mode in ("source", "binary")],
			*[f"TestPMSInstalledOverlay/{eapi}" for eapi in EAPIS],
			*[f"TestPMSInstalledDetached/{eapi}" for eapi in EAPIS],
			*[f"TestPMSSourcePhaseOrder/{eapi}/{mode}" for eapi in EAPIS for mode in ("enabled", "disabled", "restricted")],
			*[f"TestPMSBinaryBuildOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPrefixBinaryBuildOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinaryReplacementOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPrefixBinaryReplacementOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinarySlotMoveOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBuiltFlagDomain/{eapi}" for eapi in EAPIS],
			*[f"TestPMSImplicitIUSE/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMultipleReplacements/{eapi}" for eapi in EAPIS],
			*[f"TestPMSReplacementPhases/{eapi}" for eapi in EAPIS],
			*[f"TestPMSConnectedVariables/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPrefixLifecycle/{eapi}" for eapi in EAPIS],
			*[f"TestPMSPrefixQueryDomains/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRequiredSlotBinding/{api}" for api in EAPIS],
			*[f"TestPMSPrefixSlotBindings/{eapi}" for eapi in EAPIS]],
		"internal/resolve": ["TestProfileCandidateCache", "TestProfileActionRestrictions",
			"TestPMSReplacementDomain", *[f"TestPMSDowngradePlan/{eapi}" for eapi in EAPIS],
			*[f"TestPMSSourceSelection/{api}" for api in EAPIS],
			*[f"TestPMSKeywordSelection/{eapi}" for eapi in EAPIS],
			"TestPMSUnknownInstalledBindings", "TestPMSUnknownDependencyClasses",
			*[f"TestPMSUnknownEAPI/{eapi}/10" for eapi in EAPIS],
			"TestEAPIDependencySyntaxContract", "TestEAPIMetadataContract", "TestEAPIDependencyClassContract", "TestEAPIInactiveAnyOfContract",
			"TestCandidateUseFlagsApplyStablePolicyOnlyToStableVersion", "TestCompleteGraphSlotOperatorConsumers", "TestCompleteGraphImplicitSubslotTransitions",
			"TestPMSImplicitCandidateFlags", "TestStrongBlockCycleAndInactiveChoice",
			"TestStrongBlockCannotBreakBuildDependency", "TestDepartingStrongBlock",
			"TestStrongBlockIndependentRoot", "TestRepositoryQualifiedDomainRemovals", "TestStrongBlockSameSlotPredecessor",
			"TestResolveCompleteGraphDoesNotRebuildRemovedPerlCore",
			*[f"TestPMSDeparture/{eapi}/{case}" for eapi in EAPIS for case in (
				"version", "binding", "flags", "inactive", "compatible", "alternative", "partial", "broken")],
			*[f"TestPMSUnmergeChoices/{eapi}/{case}" for eapi in EAPIS for case in (
				"alternative", "elf", "cycle", "damaged", "inactive", "hookless", "retained")],
			*[f"TestPMSDepartureSlots/{eapi}" for eapi in EAPIS],
			*[f"TestPMSDepartureConflict/{eapi}" for eapi in EAPIS],
			*[f"TestPMSExactTransaction/{api}" for api in EAPIS],
			*[f"TestPMSPhaseOrder/{eapi}/{field}" for eapi in EAPIS
				for field in ("DEPEND", "BDEPEND", "IDEPEND", "RDEPEND") if eapi != "7" or field != "IDEPEND"],
			*[f"TestPMSDependencyCycle/{eapi}/{case}" for eapi in EAPIS
				for case in ("runtime", "build", "mixed", "old", "alternative", "partial-alternative")],
			*[f"TestPMSFalseCycle/{eapi}" for eapi in EAPIS],
			*[f"TestPMSStrongReplacementOrder/{eapi}" for eapi in EAPIS],
			*[f"TestPMSDependencyFlagDomain/{eapi}" for eapi in EAPIS],
			*[f"TestPMSSelectiveSources/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProviderQueries/{eapi}" for eapi in EAPIS],
			*[f"TestPMSProviderRepair/{eapi}" for eapi in EAPIS],
			*[f"TestPMSNoReplaceVersions/{eapi}" for eapi in EAPIS],
			*[f"TestPMSVersionSelection/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRecipeNames/{eapi}" for eapi in EAPIS],
			*[f"TestPMSMetadataFlagDomain/{eapi}" for eapi in EAPIS],
			*[f"TestPMSUseDependencyCorpus/{api}" for api in EAPIS],
			*[f"TestPMSDependencySpacing/{eapi}" for eapi in EAPIS],
			*[f"TestPMSDependencyChoices/{eapi}" for eapi in EAPIS],
			*[f"TestPMSVerifyDependencyChoices/{eapi}" for eapi in EAPIS],
			*[f"TestPMSLicenseAlternatives/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRequiredUse/{eapi}" for eapi in EAPIS],
			*[f"TestPMSRequiredUseMask/{eapi}" for eapi in EAPIS],
			*[f"TestPMSBinaryAtomGrammar/{api}" for api in EAPIS],
			*[f"TestPMSArchiveDependencies/{api}" for api in EAPIS],
			*[f"TestPMSSourceSlotRestrictions/{eapi}" for eapi in EAPIS]],
	},
	"interop": {
		"internal/phaseproto": [*[f"TestNativeEconfBuildTuple/{api}" for api in EAPIS],
			*[f"TestDocintoPortageReset/{api}/{mode}" for api in EAPIS for mode in ("ordinary", "prefix")]],
		"internal/integration": ["TestPortageMetadataEAPIIdentity"],
		"internal/oplock": ["TestPortageLockHandoff", "TestRecordPathIdentity"],
		"internal/planvalidate": ["TestFrozenKeywordPolicy"],
		"internal/planadapter": ["TestFreezeSubslotPolicy"],
		"internal/portage": [*[f"TestNativeBuildTuple/{mode}" for mode in ("unset", "native", "override-host", "cross", "override-build", "empty")],
			"TestKeywordChanges", "TestLocalProfilePolicy", "TestLocalProfileErrors", "TestGeneratedProtection", "TestRescueProtectionEnvironment"],
		"internal/repositoryquery": ["TestBinaryRequiredUse", *[f"TestRepeatedIUSE/{eapi}" for eapi in EAPIS]],
		"internal/resolve": ["TestRepeatedIUSE", "TestPortageUseDependencyAgreement", "TestPortageRequiredUseAgreement"],
		"internal/binpkg": [
			*[f"TestPkgcoreCapture/{mode}" for mode in ("recovery", "gpkg", "unmarked", "wrong-record", "empty", "partial")],
			"TestPackagesIndexCrossReadsWithInstalledPortage", "TestPrefixIndexAndSelection",
			"TestAriseGPKGIsReadableByInstalledPortage", "TestPortageGPKGIsReadableByArise",
			"TestAriseXPAKIsReadableByInstalledPortage", "TestPortageRewrittenXPAKIsReadableByArise",
		],
		"internal/configprotect": ["TestRootRules"],
		"internal/merge": ["TestPrefixMergePolicy"],
		"internal/rebuild": ["TestPkgcoreTemporaryDirectory", "TestInstallPortageGeneratedBinary", "TestInstallPortagePrefixBinary", "TestPrefixBinaryTargetMismatch", "TestPrefixBinaryVisibility", "TestSignedBinaryHooks/success", "TestSignedBinaryHooks/slot-move",
			*[f"TestPortagePhaseNames/{eapi}" for eapi in EAPIS]],
		"cmd/arise": ["TestInspectRepositoryRoots", "TestPrefixCLI", "TestPrefixConfig", "TestPrefixProtectionQueries", "TestInfoUseExpandDescriptions",
			*[f"TestPkgcoreRemoval/{mode}" for mode in ("implicit", "moved", "unmarked", "partial", "empty", "wrong-api", "contradiction", "marker-drift")],
			*[f"TestMovedSavedRemoval/{mode}" for mode in ("chain", "category", "name", "missing", "foreign", "revision",
				"api", "partial", "conflicting", "wrong-record", "changed")]],
	},
	"recovery": {
		"internal/oplock": [f"TestPhaseReleaseAcrossFork/{mode}" for mode in ("install", "build", "hook")],
		"internal/planvalidate": [f"TestDeferredRepairFindings/{case}" for case in (
			"unrelated", "any-of", "required-use", "direct", "build-chain", "new", "blocker", "binary", "partial", "truncated", "replaced")],
		"internal/integration": [f"TestPMSPhaseExecution/{api}/postinst-failure" for api in EAPIS],
		"internal/portage": ["TestUnsafeProtectionEnvironment"],
		"internal/phaseproto": ["TestWorkerUseDisconnect", "TestWorkerUseProtocol"],
		"internal/vdb": ["TestLifecycleUse", "TestLifecycleUseSpecialFiles"],
		"internal/merge": [*[f"TestPrefixMergeRefusal/{case}" for case in ("image", "alias", "counter", "hardlink", "registry", "contents", "record", "unmerge")],
			*[f"TestSharedRemoval/{action}/{mode}" for action in ("uninstall", "upgrade", "reinstall")
				for mode in ("directory", "alias", "reverse", "distinct", "final-link", "rollback")],
			*[f"TestOwnedDirectoryCollision/{mode}" for mode in ("file", "link", "shared")],
			*[f"TestPreservedCleanup/{mode}" for mode in ("prefix", "alias", "malformed", "unreadable", "required", "rollback")],
			*[f"TestRemovalMetadata/{mode}" for mode in ("fifo", "symlink", "legacy", "malformed", "needed-fifo", "needed-symlink")],
			"TestRegularComparisonBoundaries", "TestRegularMergeNoRedirect",
			"TestSlotMoveRollback", "TestDirectoryAliasSharedDestination",
			*[f"TestDirectoryAliasGuards/{case}" for case in ("escape", "root", "owned", "reverse", "duplicate", "protected")]],
		"internal/binpkg": ["TestGPKGStream", "TestGPKGOutputInsideImage"],
		"internal/rebuild": ["TestDirectUnsupportedEAPI", "TestPMSPrivateStageCancellation", "TestInstallBinaryPackageSnapshot", "TestBinaryRemovalSnapshot",
			*[f"TestPrefixBinaryImageBoundary/{case}" for case in ("archive", "preinst")],
			*[f"TestBinaryLifecycleRefusal/{case}" for case in ("wrong-key", "unsigned-policy", "missing-function", "pretend", "setup")],
			*[f"TestBinaryReplacementRollback/{case}" for case in ("prerm", "postrm", "incompatible", "missing-state", "damaged", "mismatched")]],
		"internal/fetch": ["TestSharedDistfileIndependentPolicy", "TestDistfileCacheIdentity", "TestTransferManifestBound", "TestFTPContextCancellation", "TestHTTPDistfileRepresentation"],
		"internal/vdbrepair": ["TestRejectStaleEclassRepair"],
		"internal/executor": [*[f"TestPostCommitBarrier/jobs={jobs}" for jobs in (1, 3)],
			"TestResumeLeaseCoversPreflight", "TestResumeRechecksAfterPreflight",
			"TestResumeRejectsCheckpointAdvancedDuringPlanning", "TestCheckpointLeaseCoversFinalBookkeeping",
			*[f"TestPreBuildBlockerFailure/{case}" for case in ("bad-id","preflight","recovery","build")]],
		"internal/moveinst": ["TestSavedRecipeCollision", "TestApplyIsJournaledAndIdempotent", "TestApplyRollsBackRenameAndMetadataOnFailure"],
		"cmd/arise": [*[f"TestMutationGuardSavedConfig/{case}" for case in ("upgrade", "first", "edited", "other", "policy", "rollback", "redirected", "unowned", "mode", "staged", "sibling-slot", "preserved", "postinst", "directory")],
			*[f"TestRemovalToolFailure/{api}" for api in ("8", "9")],
			"TestRecoveryPolicyScope", "TestTargetedRecovery", "TestRecoveryPolicyApproval",
			*[f"TestPMSInstalledDescriptions/{eapi}/{mode}" for eapi in EAPIS
				for mode in ("annotate", "missing", "fallback", "orphan", "ambiguous")],
			"TestMaintainWorldUnknownEAPI", "TestWorldPlanBindsEclasses",
			"TestDoctorInstalledConstraints", "TestSlotMoveApproval", "TestMoveInstRepositoryDrift/profile-eapi", "TestMoveInstRepositoryDrift/linked-update",
			"TestRehearseBeforeBuildRemoval", "TestCompareSavedPlanRemovalTiming", "TestIndexEvaluatesUncachedOverlayAndPreservesPreviousOnFailure", "TestRescueSavedApprovalAndDrift", "TestRescueUnavailableDatabaseKeepsPortageEvidence"],
		"internal/journal": ["TestCommitFaultsLeaveARecoverableDurableState", "TestOpenIgnoresTornFinalCaptureRecord",
			"TestRejectInvalidFileState", "TestRollbackLegacyFileState",
			*[f"TestRollbackFileState/{kind}" for kind in ("file", "directory", "symlink")]],
		"internal/recoveryset": ["TestSlotMoveRestore", "TestRestorePreservesCapturedVDBBytes", "TestRestorePreservesLocalConfigAcrossRetries"],
		"internal/integration/retry": [f"TestInterruptedCommit/{api}/{stage}" for api in EAPIS
			for stage in ("commit", "finalize", "missing-checkpoint")],
		"internal/resumemaint": ["TestInterruptedFinalization"],
		"internal/resolve": ["TestResumePinnedBlockerReplacement", "TestResumeCommitFence"],
		"internal/launchers": ["TestBootstrapSurvivingInterpreter", "TestToolsRefuseChangedSourceAndExistingDestination"],
	},
}


# Keep the three published evidence manifests replayable. Launch checks run
# independently, and only the userpriv fixture requires a privileged guest.
TARGETS = {
	**CHECKS,
	"rescue-query": {
		"cmd/arise": ["TestPhaseQueryPrivateExecutable"],
		"internal/phaseproto": [f"TestBashWorkerQueryExecFailure/{query}" for query in ("has_version", "best_version")],
	},
	"rescue-userpriv": {
		"internal/phaseproto": ["TestPortageWorkerStartsOutsideInaccessibleCallerDirectory"],
	},
}


def discrepancies(events, required):
	passed, failed = set(), set()
	for event in events:
		name = event.get("Test", "(package)")
		if event["Action"] == "pass":
			passed.add(name)
		elif event["Action"] in ("skip", "fail"):
			failed.add(name)
	return sorted((set(required) - passed) | failed)


def check(go, package, required):
	names = sorted({re.escape(case.split("/")[0]) for case in required})
	pattern = "^(" + "|".join(names) + ")$"
	result = subprocess.run([go, "test", "-count=1", "-json", "-run", pattern, "./" + package],
		stdout=subprocess.PIPE, text=True)
	events = [json.loads(line) for line in result.stdout.splitlines()]
	missing = discrepancies(events, required)
	if result.returncode or missing:
		for event in events:
			if event["Action"] == "output":
				sys.stderr.write(event["Output"])
		print(f"{package} failed, skipped or absent cases: {', '.join(missing)}", file=sys.stderr)
		return False
	print(f"{package} passed {len(required)} required cases")
	return True


if __name__ == "__main__":
	parser = argparse.ArgumentParser(description=__doc__)
	parser.add_argument("track", choices=TARGETS)
	parser.add_argument("--go", default="go")
	args = parser.parse_args()
	results = [check(args.go, pkg, cases) for pkg, cases in TARGETS[args.track].items()]
	sys.exit(0 if all(results) else 1)
