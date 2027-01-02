package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"strings"
)

const (
	sarifSchemaURI     = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifSourceRoot    = "%SRCROOT%"
	ruleIncomplete     = "EM-INCOMPLETE"
	incompleteHeadline = "ExposureMap could not analyze this change"
)

// sarifRuleDescriptions covers every finding title one rule can produce.
var sarifRuleDescriptions = map[string]string{
	"EM-COMPOSE-001": "New host port published",
	"EM-COMPOSE-002": "Host binding widened from loopback",
	"EM-COMPOSE-003": "Host network mode introduced",
	"EM-COMPOSE-004": "Host-exposed service gained access to the host",
	"EM-COMPOSE-005": "Host-exposed service gained a data-service path",
	ruleIncomplete:   incompleteHeadline,
}

// Location is a line in a file, relative to the repository root.
type Location struct {
	Path string
	Line int
}

// Locations places findings in the head revision.
type Locations struct {
	// Default is used when the service has no known location.
	Default  Location
	Services map[string]Location
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID               string    `json:"id"`
	ShortDescription sarifText `json:"shortDescription"`
}

type sarifResult struct {
	RuleID              string            `json:"ruleId"`
	Level               string            `json:"level"`
	Message             sarifText         `json:"message"`
	Locations           []sarifLocation   `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Properties          map[string]string `json:"properties,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation struct {
		ArtifactLocation struct {
			URI       string `json:"uri"`
			URIBaseID string `json:"uriBaseId"`
		} `json:"artifactLocation"`
		Region struct {
			StartLine int `json:"startLine"`
		} `json:"region"`
	} `json:"physicalLocation"`
}

type sarifNotification struct {
	Level   string    `json:"level"`
	Message sarifText `json:"message"`
}

type sarifInvocation struct {
	ExecutionSuccessful        bool                `json:"executionSuccessful"`
	ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRun struct {
	Tool struct {
		Driver sarifDriver `json:"driver"`
	} `json:"tool"`
	OriginalURIBaseIDs map[string]map[string]sarifText `json:"originalUriBaseIds"`
	Invocations        []sarifInvocation               `json:"invocations"`
	Results            []sarifResult                   `json:"results"`
}

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

// RenderSARIF writes the findings as a deterministic SARIF 2.1.0 log.
//
// Every result has level "warning" and no security severity, because code hosts
// fail a check on errors and on high severities. An incomplete report becomes a
// result of its own: an empty result list would look like a clean analysis.
func RenderSARIF(writer io.Writer, value Report, locations Locations) error {
	value = normalizedReport(value)
	run := sarifRun{
		OriginalURIBaseIDs: map[string]map[string]sarifText{
			sarifSourceRoot: {"description": {Text: "The root of the repository."}},
		},
		Invocations: []sarifInvocation{{ExecutionSuccessful: value.Complete}},
		Results:     []sarifResult{},
	}
	run.Tool.Driver = sarifDriver{
		Name:           "ExposureMap",
		Version:        value.AnalyzerVersion,
		InformationURI: "https://github.com/iuliandita/exposuremap",
		Rules:          []sarifRule{},
	}
	for _, diagnostic := range value.Diagnostics {
		run.Invocations[0].ToolExecutionNotifications = append(
			run.Invocations[0].ToolExecutionNotifications,
			sarifNotification{Level: "warning", Message: sarifText{singleLine(diagnostic)}},
		)
	}
	if !value.Complete {
		run.addResult(
			ruleIncomplete,
			incompleteHeadline+", so exposure changes may be missing from this report. "+singleLine(strings.Join(value.Diagnostics, "; ")),
			locations.Default, fingerprint(ruleIncomplete), nil,
		)
	}
	for _, finding := range value.Findings {
		location, exists := locations.Services[finding.Service]
		if !exists {
			location = locations.Default
		}
		lines := []string{finding.Title + " (" + finding.Service + "): " + finding.Evidence}
		lines = append(lines, finding.Impact...)
		lines = append(lines, finding.Remediation)
		for index := range lines {
			lines[index] = sarifEscape(singleLine(lines[index]))
		}
		run.addResult(
			finding.RuleID, strings.Join(lines, "\n\n"), location,
			fingerprint(finding.RuleID, finding.Service, finding.Evidence),
			map[string]string{
				"severity":   finding.Severity,
				"confidence": finding.Confidence,
				"service":    finding.Service,
			},
		)
	}
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(sarifLog{Schema: sarifSchemaURI, Version: "2.1.0", Runs: []sarifRun{run}})
}

func (run *sarifRun) addResult(
	ruleID, message string, location Location, fingerprint string, properties map[string]string,
) {
	rules := run.Tool.Driver.Rules
	// Results arrive sorted by rule, so a known rule is always the last one.
	if len(rules) == 0 || rules[len(rules)-1].ID != ruleID {
		run.Tool.Driver.Rules = append(rules, sarifRule{ID: ruleID, ShortDescription: sarifText{sarifRuleDescriptions[ruleID]}})
	}
	var physical sarifLocation
	// String also keeps a colon in the first segment from becoming a scheme.
	physical.PhysicalLocation.ArtifactLocation.URI = (&url.URL{Path: location.Path}).String()
	physical.PhysicalLocation.ArtifactLocation.URIBaseID = sarifSourceRoot
	physical.PhysicalLocation.Region.StartLine = max(location.Line, 1)
	run.Results = append(run.Results, sarifResult{
		RuleID: ruleID, Level: "warning", Message: sarifText{message},
		Locations:           []sarifLocation{physical},
		PartialFingerprints: map[string]string{"exposuremap/v1": fingerprint},
		Properties:          properties,
	})
}

func fingerprint(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// sarifEscape keeps file content from becoming an embedded link in a message.
func sarifEscape(value string) string {
	return strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`).Replace(value)
}
