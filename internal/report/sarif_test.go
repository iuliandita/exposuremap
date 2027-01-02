package report_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/report"
)

type sarifDocument struct {
	Runs []struct {
		Tool struct {
			Driver struct {
				Rules []struct {
					ID         string         `json:"id"`
					Properties map[string]any `json:"properties"`
				} `json:"rules"`
			} `json:"driver"`
		} `json:"tool"`
		Invocations []struct {
			ExecutionSuccessful bool `json:"executionSuccessful"`
		} `json:"invocations"`
		Results []struct {
			RuleID  string `json:"ruleId"`
			Level   string `json:"level"`
			Message struct {
				Text string `json:"text"`
			} `json:"message"`
			Locations []struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI string `json:"uri"`
					} `json:"artifactLocation"`
					Region struct {
						StartLine int `json:"startLine"`
					} `json:"region"`
				} `json:"physicalLocation"`
			} `json:"locations"`
			PartialFingerprints map[string]string `json:"partialFingerprints"`
		} `json:"results"`
	} `json:"runs"`
}

func TestRenderSARIFPlacesFindings(t *testing.T) {
	value := report.Complete(nil, []report.Finding{
		{RuleID: "EM-COMPOSE-004", Title: "Host-exposed service became privileged", Severity: "high", Service: "web", Evidence: "privileged: false -> true"},
		{RuleID: "EM-COMPOSE-004", Title: "Host-exposed service gained a sensitive mount", Severity: "high", Service: "included", Evidence: "mount [x](https://example.com) -> /x", Impact: []string{"An effect."}},
	})
	document := renderSARIF(t, value, report.Locations{
		Default:  report.Location{Path: "deploy dir/compose.yaml", Line: 1},
		Services: map[string]report.Location{"web": {Path: "x:compose.prod.yaml", Line: 7}},
	})
	run := document.Runs[0]
	if len(run.Results) != 2 || len(run.Tool.Driver.Rules) != 1 || !run.Invocations[0].ExecutionSuccessful {
		t.Fatalf("run = %#v", run)
	}
	if len(run.Tool.Driver.Rules[0].Properties) != 0 {
		t.Errorf("rule properties = %#v, want none that could set a severity", run.Tool.Driver.Rules[0].Properties)
	}
	want := map[string]struct {
		uri  string
		line int
	}{"included": {"deploy%20dir/compose.yaml", 1}, "web": {"./x:compose.prod.yaml", 7}}
	for index, service := range []string{"included", "web"} {
		result := run.Results[index]
		location := result.Locations[0].PhysicalLocation
		if location.ArtifactLocation.URI != want[service].uri || location.Region.StartLine != want[service].line {
			t.Errorf("%s location = %#v, want %#v", service, location, want[service])
		}
		if result.Level != "warning" {
			t.Errorf("%s level = %q, want warning", service, result.Level)
		}
	}
	if text := run.Results[0].Message.Text; strings.Contains(text, "[x](") || !strings.Contains(text, "An effect.") {
		t.Errorf("message = %q", text)
	}
	if run.Results[0].PartialFingerprints["exposuremap/v1"] == run.Results[1].PartialFingerprints["exposuremap/v1"] {
		t.Error("different findings share a fingerprint")
	}
}

func TestRenderSARIFMakesIncompleteAnalysisVisible(t *testing.T) {
	document := renderSARIF(t, report.Incomplete("head: unsupported"), report.Locations{Default: report.Location{Path: "compose.yaml", Line: 1}})
	run := document.Runs[0]
	if run.Invocations[0].ExecutionSuccessful || len(run.Results) != 1 || run.Results[0].RuleID != "EM-INCOMPLETE" {
		t.Fatalf("run = %#v, want one visible incomplete result", run)
	}
}

func renderSARIF(t *testing.T, value report.Report, locations report.Locations) sarifDocument {
	t.Helper()
	var output strings.Builder
	if err := report.RenderSARIF(&output, value, locations); err != nil {
		t.Fatalf("RenderSARIF() error = %v", err)
	}
	var document sarifDocument
	if err := json.Unmarshal([]byte(output.String()), &document); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	return document
}
