package report

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// RenderJSON writes an indented deterministic JSON report.
func RenderJSON(writer io.Writer, value Report) error {
	value = normalizedReport(value)
	encoder := json.NewEncoder(writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

// RenderMarkdown writes a deterministic human-readable report.
func RenderMarkdown(writer io.Writer, value Report) error {
	value = normalizedReport(value)
	var output strings.Builder
	fmt.Fprintln(&output, "# ExposureMap report")
	fmt.Fprintln(&output)
	fmt.Fprintf(&output, "Status: `%s`\n\n", value.Status)
	analysis := "incomplete"
	if value.Complete {
		analysis = "complete"
	}
	fmt.Fprintf(&output, "Analysis: %s\n\n", analysis)
	fmt.Fprintf(&output, "Changes: %d\n", len(value.Changes))
	fmt.Fprintf(&output, "Findings: %d\n", len(value.Findings))

	if len(value.Diagnostics) > 0 {
		fmt.Fprintln(&output, "\n## Diagnostics")
		for _, diagnostic := range value.Diagnostics {
			fmt.Fprintf(&output, "\n- %s", singleLine(diagnostic))
		}
		fmt.Fprintln(&output)
	}

	fmt.Fprintln(&output, "\n## Changes")
	fmt.Fprintln(&output)
	switch {
	case !value.Complete:
		fmt.Fprintln(&output, "No changes were evaluated because analysis is incomplete.")
	case len(value.Changes) == 0:
		fmt.Fprintln(&output, "No observed host-port, proxy-route, or peer-path changes.")
	default:
		for _, change := range value.Changes {
			if change.Target == "" {
				fmt.Fprintf(
					&output,
					"- `%s`: `%s`: `%s` to `%s`\n",
					inlineCode(string(change.Kind)),
					inlineCode(change.Source),
					inlineCode(change.Base),
					inlineCode(change.Head),
				)
				if change.Note != "" {
					fmt.Fprintf(&output, "  - %s\n", singleLine(change.Note))
				}
				continue
			}
			format := "- `%s`: `%s -> %s -> %s`\n"
			if change.Kind == ChangeInternalPathAdded || change.Kind == ChangeInternalPathRemoved {
				format = "- `%s`: `%s <-> %s <-> %s`\n"
			}
			fmt.Fprintf(
				&output,
				format,
				inlineCode(string(change.Kind)),
				inlineCode(change.Source),
				inlineCode(change.Network),
				inlineCode(change.Target),
			)
		}
	}

	if len(value.Findings) == 0 {
		fmt.Fprintln(&output, "\n## Findings")
		fmt.Fprintln(&output)
		if value.Complete {
			fmt.Fprintln(&output, "No warning-level boundary widening was detected within observed inputs.")
		} else {
			fmt.Fprintln(&output, "No findings were evaluated because analysis is incomplete.")
		}
	} else {
		for _, finding := range value.Findings {
			fmt.Fprintf(&output, "\n## %s: %s\n\n", singleLine(finding.RuleID), singleLine(finding.Title))
			fmt.Fprintf(&output, "- Severity: `%s`\n", inlineCode(finding.Severity))
			fmt.Fprintf(&output, "- Confidence: `%s`\n", inlineCode(finding.Confidence))
			fmt.Fprintf(&output, "- Service: `%s`\n", inlineCode(finding.Service))
			fmt.Fprintf(&output, "- Evidence: `%s`\n", inlineCode(finding.Evidence))
			fmt.Fprintf(&output, "- Base: %s\n", singleLine(finding.Base))
			fmt.Fprintf(&output, "- Head: %s\n", singleLine(finding.Head))
			if len(finding.Impact) > 0 {
				fmt.Fprint(&output, "\n### Impact\n\n")
				for _, impact := range finding.Impact {
					fmt.Fprintf(&output, "- %s\n", singleLine(impact))
				}
			}
			fmt.Fprintln(&output, "\n### Remediation")
			fmt.Fprintf(&output, "\n%s\n", singleLine(finding.Remediation))
		}
	}
	_, err := io.WriteString(writer, output.String())
	return err
}

func normalizedReport(value Report) Report {
	value.Changes = SortChanges(value.Changes)
	if value.Changes == nil {
		value.Changes = []Change{}
	}
	value.Findings = SortFindings(value.Findings)
	if value.Findings == nil {
		value.Findings = []Finding{}
	}
	for index := range value.Findings {
		if value.Findings[index].Impact == nil {
			value.Findings[index].Impact = []string{}
		}
	}
	value.Diagnostics = slices.Clone(value.Diagnostics)
	slices.Sort(value.Diagnostics)
	return value
}

func inlineCode(value string) string {
	return strings.ReplaceAll(singleLine(value), "`", "'")
}

func singleLine(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return value
}
