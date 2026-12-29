// arise-plan-compare runs equivalent pretend plans and explains their action-set differences.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/plancompare"
	"github.com/airencracken/arise/internal/planvalidate"
)

type report struct {
	Lost                        map[string][]string           `json:"requirements_lost_if_skipped_providers_change,omitempty"`
	Missing                     []string                      `json:"absent_from_partial_portage_plan,omitempty"`
	Skipped                     []skippedUpdate               `json:"portage_skipped,omitempty"`
	Review                      string                        `json:"review"`
	IntentionalRepairs          int                           `json:"intentional_repairs"`
	UnexplainedActions          int                           `json:"unexplained_actions"`
	ArisePreExisting            int                           `json:"arise_pre_existing"`
	PortagePreExisting          int                           `json:"portage_pre_existing"`
	AriseCount                  int                           `json:"arise_count"`
	EmergeCount                 int                           `json:"emerge_count"`
	AriseVerified               bool                          `json:"arise_verified"`
	PortageResolved             bool                          `json:"portage_resolved"`
	ComparisonClass             string                        `json:"comparison_class"`
	Accepted                    bool                          `json:"accepted"`
	Equivalent                  bool                          `json:"equivalent"`
	Differences                 []plancompare.Difference      `json:"differences,omitempty"`
	ActionDiagnosticsTruncated  bool                          `json:"action_diagnostics_truncated"`
	OmittedActionDiagnostics    int                           `json:"omitted_action_diagnostics"`
	StateDifferences            []plancompare.StateDifference `json:"state_differences,omitempty"`
	StateComparisonTruncated    bool                          `json:"state_comparison_truncated"`
	OmittedStateDifferences     int                           `json:"omitted_state_differences"`
	AriseValidationViolations   []string                      `json:"arise_validation_violations,omitempty"`
	PortageValidationViolations []string                      `json:"portage_validation_violations,omitempty"`
}

type commandResult struct {
	stdout string
	stderr string
	err    error
}

func main() {
	arisePath := flag.String("arise", "arise", "Arise executable")
	emergePath := flag.String("emerge", "emerge", "emerge executable")
	ariseDB := flag.String("arise-db", "", "Arise metadata database path")
	ariseRepo := flag.String("arise-repo", "", "Arise repository path")
	target := flag.String("target", "@world", "package atom or set")
	operation := flag.String("operation", "update", "Arise operation")
	completeGraph := flag.Bool("complete-graph", true, "enable complete-graph resolution")
	deep := flag.Bool("deep", false, "enable deep dependency traversal")
	newUse := flag.Bool("newuse", false, "rebuild when USE configuration changed")
	withBdeps := flag.String("with-bdeps", "auto", "build dependency mode: y, n, or auto")
	backtrack := flag.Int("backtrack", 20, "backtrack limit for both resolvers")
	jsonOutput := flag.Bool("json", false, "emit JSON")
	check := flag.Bool("check-differences", false, "require equivalent validated states and no unexplained action differences")
	ariseStatePath := flag.String("arise-state", "", "versioned frozen Arise fixture and plan for independent final-state validation")
	portageStatePath := flag.String("portage-state", "", "versioned frozen Portage fixture and plan for independent final-state validation")
	policyPath := flag.String("classification-policy", "", "versioned required/optional/policy-equivalent classification policy")
	captureDir := flag.String("capture-dir", "", "write deterministic frozen comparison documents to this directory")
	replayDir := flag.String("replay-dir", "", "revalidate a frozen capture without launching either package manager")
	flag.Parse()
	if *replayDir != "" {
		flag.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "json", "replay-dir", "check-differences":
			default:
				fatal(fmt.Errorf("--%s cannot be used with --replay-dir", f.Name))
			}
		})
		if flag.NArg() != 0 {
			fatal(fmt.Errorf("unexpected replay arguments"))
		}
		result, err := replayCapture(*replayDir)
		if err != nil {
			fatal(err)
		}
		printReport(result, *jsonOutput, *check)
		return
	}
	if *withBdeps != "auto" && *withBdeps != "y" && *withBdeps != "n" {
		fatal(fmt.Errorf("--with-bdeps must be auto, y, or n"))
	}

	ariseArgs := []string{"--json", "--include-validation-fixture", "--pretend", fmt.Sprintf("--backtrack=%d", *backtrack)}
	if *ariseDB != "" {
		ariseArgs = append(ariseArgs, "--db", *ariseDB)
	}
	if *ariseRepo != "" {
		ariseArgs = append(ariseArgs, "--repo", *ariseRepo)
	}
	if *completeGraph {
		ariseArgs = append(ariseArgs, "--complete-graph")
	}
	if *deep {
		ariseArgs = append(ariseArgs, "--deep")
	}
	if *newUse {
		ariseArgs = append(ariseArgs, "--newuse")
	}
	if *withBdeps != "auto" {
		ariseArgs = append(ariseArgs, "--with-bdeps="+*withBdeps)
	}
	operationArgs, err := ariseOperationArgs(*operation, *target)
	if err != nil {
		fatal(err)
	}
	ariseArgs = append(ariseArgs, operationArgs...)
	// Verbose output is required for Portage to retain slot, repository and USE
	// information in each action line.
	emergeArgs := []string{"--pretend", "--verbose", "--color=n", "--jobs=1", fmt.Sprintf("--backtrack=%d", *backtrack)}
	if *operation == "update" {
		emergeArgs = append(emergeArgs, "--update")
	}
	if *completeGraph {
		emergeArgs = append(emergeArgs, "--complete-graph=y")
	}
	if *deep {
		emergeArgs = append(emergeArgs, "--deep")
	}
	if *newUse {
		emergeArgs = append(emergeArgs, "--newuse")
	}
	if *withBdeps != "auto" {
		emergeArgs = append(emergeArgs, "--with-bdeps="+*withBdeps)
	}
	emergeArgs = append(emergeArgs, *target)

	ariseResult := run(*arisePath, ariseArgs)
	emergeResult := run(*emergePath, emergeArgs)
	arisePlan, err := plancompare.ParseAriseJSON(ariseResult.stdout)
	if err != nil {
		fatal(planCommandError("Arise", ariseResult, err))
	}
	emergePlan, err := plancompare.ParseEmerge(emergeResult.stdout)
	if err != nil {
		fatal(planCommandError("emerge", emergeResult, err))
	}

	if len(emergePlan) == 0 && emergeResult.err != nil && !looksLikeEmergePlan(emergeResult.stdout) {
		fatal(planCommandError("emerge", emergeResult, fmt.Errorf("no parseable actions")))
	}

	differences := plancompare.Compare(arisePlan, emergePlan)
	ariseVerified := ariseResult.err == nil && parseAriseVerified(ariseResult.stdout)
	diagnostics := emergeResult.stderr + "\n" + emergeResult.stdout
	skipped := skippedUpdates(diagnostics)
	portageResolved := emergeResult.err == nil && !looksUnresolved(emergeResult.stderr) && len(skipped) == 0
	inputs := comparisonInputs{Skipped: skipped, SerialEmerge: true, AriseVerified: ariseVerified, PortageResolved: portageResolved, Arise: arisePlan, Portage: emergePlan}
	fixture, ariseValidationPlan, captured, captureErr := plancompare.ParseAriseValidation(ariseResult.stdout)
	if captureErr != nil {
		fatal(captureErr)
	}
	if !captured && len(arisePlan) == 0 && ariseResult.err != nil {
		fatal(planCommandError("Arise", ariseResult, fmt.Errorf("no parseable actions")))
	}
	if *captureDir != "" && (!captured || *ariseStatePath != "" || *portageStatePath != "" || *policyPath != "") {
		fatal(fmt.Errorf("--capture-dir requires live plans with independent validation and no external state or policy overrides"))
	}
	var portageValidationPlan planvalidate.Plan
	var portageValidationFixture planvalidate.Fixture
	var classified plancompare.ClassifiedComparison
	var ariseAssessment, portageAssessment plancompare.StateAssessment
	if *ariseStatePath == "" && *portageStatePath == "" && captured {
		ariseAssessment = plancompare.AssessmentForFixture(fixture,
			planvalidate.ValidatePlanImpact(fixture, ariseValidationPlan),
			planvalidate.ApplyPlan(fixture.Installed, ariseValidationPlan).State,
		)
		if !portageResolved && ariseVerified {
			inputs.Lost = skippedProviderImpact(fixture.Installed, ariseValidationPlan, skipped)
		}
		if portageResolved {
			portageAssessment, portageValidationFixture, portageValidationPlan, err = plancompare.AssessmentFromExternalActions(fixture, emergePlan)
			if err != nil {
				fatal(err)
			}
		} else {
			// Preserve partial actions in inputs.json, including competing
			// versions of one slot. No resulting state exists to validate.
			portageValidationFixture = fixture
			portageValidationPlan = planvalidate.Plan{Schema: planvalidate.SchemaVersion}
		}
		policy := plancompare.ClassificationPolicyForRequest(fixture.Request, ariseAssessment, portageAssessment)
		classified, err = classifyCapture(inputs, ariseAssessment, portageAssessment, policy)
		classified = requireResolvedCommands(classified, ariseVerified, portageResolved)
		if err == nil && *captureDir != "" {
			err = writeComparisonCapture(*captureDir, *target, *operation, classified,
				plancompare.CaptureDocument(fixture, ariseValidationPlan),
				plancompare.CaptureDocument(portageValidationFixture, portageValidationPlan), policy, inputs)
		}
	} else {
		classified, err = classifyPlans(ariseVerified, portageResolved, differences, *ariseStatePath, *portageStatePath, *policyPath)
	}
	if err != nil {
		fatal(err)
	}
	classified = requireResolvedCommands(classified, ariseVerified, portageResolved)
	printReport(buildReport(inputs, classified, ariseAssessment, portageAssessment), *jsonOutput, *check)
}

func buildReport(inputs comparisonInputs, classified plancompare.ClassifiedComparison, ariseAssessment, portageAssessment plancompare.StateAssessment) report {
	r := report{
		ArisePreExisting: ariseAssessment.PreExisting, PortagePreExisting: portageAssessment.PreExisting,
		AriseCount: len(inputs.Arise), EmergeCount: len(inputs.Portage),
		AriseVerified: inputs.AriseVerified, PortageResolved: inputs.PortageResolved,
		ComparisonClass: classified.Class, Equivalent: classified.Equivalent,
		Accepted:    classificationAccepted(classified.Class),
		Differences: classified.ActionDiagnostics, StateDifferences: classified.Differences,
		ActionDiagnosticsTruncated:  classified.ActionDiagnosticsTruncated,
		OmittedActionDiagnostics:    classified.OmittedActionDiagnostics,
		StateComparisonTruncated:    classified.Truncated,
		OmittedStateDifferences:     classified.OmittedDifferences,
		AriseValidationViolations:   ariseAssessment.Violations,
		PortageValidationViolations: portageAssessment.Violations,
	}
	r.Skipped = inputs.Skipped
	r.Lost = inputs.Lost
	if inputs.AriseVerified && !inputs.PortageResolved {
		r.Missing = missingActions(inputs)
	}
	r.reviewDifferences(ariseAssessment.Validated && portageAssessment.Validated)
	return r
}

func (r *report) reviewDifferences(validated bool) {
	for _, d := range r.Differences {
		if d.Kind == "only-arise" && d.Arise != nil && d.Arise.Kind == "reinstall" && d.Arise.PhaseEnvRepair {
			r.IntentionalRepairs++
		} else {
			r.UnexplainedActions++
		}
	}
	switch {
	case !validated || r.ComparisonClass == plancompare.ClassInconclusive || r.ActionDiagnosticsTruncated || r.StateComparisonTruncated:
		r.Review = "inconclusive"
	case r.ComparisonClass == plancompare.ClassAriseInvalidPortageValid:
		r.Review = "regression-candidate"
	case !r.Equivalent || r.UnexplainedActions > 0 || r.AriseCount != r.EmergeCount+r.IntentionalRepairs:
		r.Review = "unexplained"
	case r.IntentionalRepairs > 0:
		r.Review = "intentional"
	default:
		r.Review = "match"
	}
}

func printReport(r report, jsonOutput, check bool) {
	if check {
		r.Accepted = r.Accepted && (r.Review == "match" || r.Review == "intentional")
	}
	if jsonOutput {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(r); err != nil {
			fatal(err)
		}
	} else {
		fmt.Printf("Arise actions: %d (verified: %t)\nPortage actions: %d (resolved: %t)\nClass: %s\nAccepted: %t\nAction diagnostics: %d\nFinal-state differences: %d\n",
			r.AriseCount, r.AriseVerified, r.EmergeCount, r.PortageResolved,
			r.ComparisonClass, r.Accepted, len(r.Differences), len(r.StateDifferences))
		if !r.PortageResolved || !r.AriseVerified {
			fmt.Printf("Review: %s (partial plans)\n", r.Review)
		} else {
			fmt.Printf("Review: %s (%d Arise build repairs, %d unexplained actions)\n", r.Review, r.IntentionalRepairs, r.UnexplainedActions)
		}
		r.printSkips()
		if r.ArisePreExisting > 0 || r.PortagePreExisting > 0 {
			fmt.Printf("Pre-existing validation issues remaining: Arise %d, Portage %d\n", r.ArisePreExisting, r.PortagePreExisting)
		}
		for _, difference := range r.Differences {
			fmt.Printf("  %-12s %s", difference.Kind, difference.Identity)
			if difference.Arise != nil {
				fmt.Printf("  arise=%s (%s)", difference.Arise.CPV(), difference.Arise.Kind)
				if difference.Arise.PhaseEnvRepair {
					fmt.Print(" [Arise build repair]")
				}
			}
			if difference.Emerge != nil {
				fmt.Printf("  emerge=%s (%s)", difference.Emerge.CPV(), difference.Emerge.Kind)
			}
			if len(difference.UseMismatch) > 0 {
				fmt.Printf("  flags=%s", strings.Join(difference.UseMismatch, ","))
			}
			fmt.Println()
		}
		if r.OmittedActionDiagnostics > 0 {
			fmt.Printf("  %d additional action diagnostics omitted by bounds\n", r.OmittedActionDiagnostics)
		}
		for _, difference := range r.StateDifferences {
			fmt.Printf("  final-state %-12s %-24s class=%s\n",
				difference.Kind, difference.Identity, difference.Classification)
		}
	}
	if !r.Accepted {
		os.Exit(1)
	}
}

func requireResolvedCommands(classified plancompare.ClassifiedComparison, ariseVerified, portageResolved bool) plancompare.ClassifiedComparison {
	// A failed command can print a partial or empty transaction that happens
	// to preserve a valid installed state. It is not a successful comparison.
	if !ariseVerified || !portageResolved {
		classified.Class, classified.Equivalent = plancompare.ClassInconclusive, false
	}
	return classified
}

func planCommandError(tool string, result commandResult, parseErr error) error {
	if result.err != nil {
		return fmt.Errorf("%s command failed: %w; %v\n%s", tool, result.err, parseErr, strings.TrimSpace(result.stderr))
	}
	return fmt.Errorf("%s plan: %w\n%s", tool, parseErr, strings.TrimSpace(result.stderr))
}

func ariseOperationArgs(operation, target string) ([]string, error) {
	switch operation {
	case "update":
		return []string{"--update", target}, nil
	case "install":
		return []string{"install", target}, nil
	default:
		return nil, fmt.Errorf("unsupported comparison operation %q", operation)
	}
}

func classificationAccepted(class string) bool {
	switch class {
	case plancompare.ClassEquivalentValid, plancompare.ClassValidDivergence,
		plancompare.ClassAriseValidPortageInvalid:
		return true
	default:
		return false
	}
}

func classifyPlans(ariseVerified, portageResolved bool, actionDifferences []plancompare.Difference, ariseStatePath, portageStatePath, policyPath string) (plancompare.ClassifiedComparison, error) {
	if (ariseStatePath == "") != (portageStatePath == "") {
		return plancompare.ClassifiedComparison{}, fmt.Errorf("--arise-state and --portage-state must be provided together")
	}
	if ariseStatePath == "" {
		if ariseVerified && portageResolved && len(actionDifferences) == 0 {
			return plancompare.ClassifiedComparison{
				Class: plancompare.ClassEquivalentValid, Equivalent: true,
				Differences:       []plancompare.StateDifference{},
				ActionDiagnostics: append([]plancompare.Difference(nil), actionDifferences...),
			}, nil
		}
		return plancompare.ClassifiedComparison{
			Class: plancompare.ClassInconclusive, Differences: []plancompare.StateDifference{},
			ActionDiagnostics: append([]plancompare.Difference(nil), actionDifferences...),
		}, nil
	}
	ariseState, err := readStateAssessment(ariseStatePath)
	if err != nil {
		return plancompare.ClassifiedComparison{}, err
	}
	portageState, err := readStateAssessment(portageStatePath)
	if err != nil {
		return plancompare.ClassifiedComparison{}, err
	}
	var policy plancompare.ClassificationPolicy
	if policyPath != "" {
		file, err := os.Open(policyPath)
		if err != nil {
			return plancompare.ClassifiedComparison{}, fmt.Errorf("open classification policy: %w", err)
		}
		defer file.Close()
		policy, err = plancompare.DecodePolicyDocument(file)
		if err != nil {
			return plancompare.ClassifiedComparison{}, err
		}
	}
	return plancompare.ClassifyFinalStates(ariseState, portageState, policy, actionDifferences)
}

func readStateAssessment(path string) (plancompare.StateAssessment, error) {
	file, err := os.Open(path)
	if err != nil {
		return plancompare.StateAssessment{}, fmt.Errorf("open final-state assessment %s: %w", path, err)
	}
	defer file.Close()
	state, err := plancompare.DecodeStateDocument(file)
	if err != nil {
		return plancompare.StateAssessment{}, fmt.Errorf("%s: %w", path, err)
	}
	return state, nil
}

func looksLikeEmergePlan(output string) bool {
	return strings.Contains(output, "These are the packages that would be merged") ||
		strings.Contains(output, "Total: 0 packages") ||
		strings.Contains(output, "following update(s) have been skipped")
}

func run(path string, args []string) commandResult {
	cmd := exec.Command(path, args...)
	if filepath.Base(path) == "emerge" {
		cmd.Env = withoutNews(os.Environ())
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return commandResult{stdout: stdout.String(), stderr: stderr.String(), err: err}
}

func parseAriseVerified(output string) bool {
	var envelope struct {
		Complete   bool `json:"complete"`
		Resolution struct {
			Verified     bool   `json:"verified"`
			Verification string `json:"verification"`
		} `json:"resolution"`
	}
	return json.Unmarshal([]byte(output), &envelope) == nil && envelope.Complete && envelope.Resolution.Verified && envelope.Resolution.Verification == "verified"
}

func looksUnresolved(stderr string) bool {
	return strings.Contains(stderr, "skipped due to a dependency conflict") || strings.Contains(stderr, "resulting in a slot conflict") || strings.Contains(stderr, "impossible to satisfy simultaneously") || strings.Contains(stderr, "unsatisfied")
}

func withoutNews(environment []string) []string {
	result := append([]string(nil), environment...)
	for i, entry := range result {
		if strings.HasPrefix(entry, "FEATURES=") {
			result[i] = entry + " -news"
			return result
		}
	}
	return append(result, "FEATURES=-news")
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "plan comparison:", err)
	os.Exit(2)
}
