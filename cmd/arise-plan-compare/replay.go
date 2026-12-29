package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/airencracken/arise/internal/plancompare"
)

// Store command outcomes alongside their normalized actions. An empty plan
// from a failed command must stay inconclusive when replayed offline.
type comparisonInputs struct {
	Lost            map[string][]string  `json:"requirements_lost_if_skipped_providers_change,omitempty"`
	Skipped         []skippedUpdate      `json:"portage_skipped,omitempty"`
	SerialEmerge    bool                 `json:"serial_emerge,omitempty"`
	AriseVerified   bool                 `json:"arise_verified"`
	PortageResolved bool                 `json:"portage_resolved"`
	Arise           []plancompare.Action `json:"arise"`
	Portage         []plancompare.Action `json:"portage"`
}

func captureFiles() []string {
	return []string{"arise-state.json", "portage-state.json", "classification-policy.json", "inputs.json"}
}

func readCaptureJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("unexpected trailing data in comparison capture")
	}
	return nil
}

func replayCapture(dir string) (report, error) {
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "capture.json"))
	if err != nil {
		return report{}, err
	}
	var manifest captureManifest
	if err = readCaptureJSON(manifestBytes, &manifest); err != nil {
		return report{}, err
	}
	files := captureFiles()
	if manifest.Schema != 2 || !slices.Equal(manifest.Files, files) || len(manifest.SHA256) != len(files) {
		return report{}, fmt.Errorf("offline replay requires a complete schema 2 capture with command outcomes")
	}
	// Read only the fixed filenames, and decode the same bytes we checked.
	data := make(map[string][]byte)
	for _, name := range files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return report{}, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != manifest.SHA256[name] {
			return report{}, fmt.Errorf("capture checksum mismatch for %s", name)
		}
		data[name] = b
	}
	var inputs comparisonInputs
	if err = readCaptureJSON(data["inputs.json"], &inputs); err != nil {
		return report{}, err
	}
	arise, err := plancompare.DecodeStateDocument(bytes.NewReader(data["arise-state.json"]))
	if err != nil {
		return report{}, err
	}
	portage, err := plancompare.DecodeStateDocument(bytes.NewReader(data["portage-state.json"]))
	if err != nil {
		return report{}, err
	}
	policy, err := plancompare.DecodePolicyDocument(bytes.NewReader(data["classification-policy.json"]))
	if err != nil {
		return report{}, err
	}
	if len(inputs.Skipped) > 0 {
		inputs.PortageResolved = false
	}
	if !inputs.PortageResolved {
		portage = plancompare.StateAssessment{}
	}
	comparison, err := classifyCapture(inputs, arise, portage, policy)
	if err != nil {
		return report{}, err
	}
	comparison = requireResolvedCommands(comparison, inputs.AriseVerified, inputs.PortageResolved)
	return buildReport(inputs, comparison, arise, portage), nil
}

// A rejected resolver output can contain duplicate versions for one slot.
// Keep it for diagnosis without treating it as an applied transaction.
func classifyCapture(inputs comparisonInputs, arise, portage plancompare.StateAssessment, policy plancompare.ClassificationPolicy) (plancompare.ClassifiedComparison, error) {
	if !inputs.PortageResolved || !inputs.AriseVerified {
		return plancompare.ClassifiedComparison{Class: plancompare.ClassInconclusive}, nil
	}
	// Legacy captures alphabetized actions. We cannot infer a serial order.
	if !inputs.SerialEmerge && len(inputs.Portage) > 1 {
		portage.Validated = false
	}
	return plancompare.ClassifyFinalStates(arise, portage, policy, plancompare.Compare(inputs.Arise, inputs.Portage))
}
