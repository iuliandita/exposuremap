package report

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Mermaid refuses a longer text, and up to version 12 also more edges. The text
// limit leaves room for the last lines.
const (
	maxMermaidEdges = 500
	maxMermaidBytes = 45_000
)

// RenderMermaid writes the informational changes as a deterministic flowchart.
// Solid edges are exposure that head adds, dotted edges exposure that it removes.
func RenderMermaid(writer io.Writer, value Report) error {
	value = normalizedReport(value)
	var output strings.Builder
	fmt.Fprintln(&output, "flowchart LR")
	switch {
	case !value.Complete:
		fmt.Fprintln(&output, `  note["Analysis is incomplete. No changes were evaluated."]`)
	case len(value.Changes) == 0:
		fmt.Fprintln(&output, `  note["No observed host-port, proxy-route, or peer-path changes."]`)
	default:
		renderMermaidChanges(&output, value)
	}
	_, err := io.WriteString(writer, output.String())
	return err
}

func renderMermaidChanges(output *strings.Builder, value Report) {
	nodes := make(map[string]string)
	var drawn strings.Builder
	node := func(service string) string {
		id, exists := nodes[service]
		if !exists {
			id = fmt.Sprintf("s%d", len(nodes)+1)
			nodes[service] = id
			fmt.Fprintf(&drawn, "  %s[\"%s\"]\n", id, mermaidText(service))
		}
		return id
	}
	proxyRoute := func(change Change) bool { return strings.HasPrefix(string(change.Kind), "proxy-") }
	if slices.ContainsFunc(value.Changes, func(change Change) bool {
		return change.Target == "" && !proxyRoute(change) && change.Kind != ChangeSharedNetwork
	}) {
		fmt.Fprintln(output, `  host(("host"))`)
	}
	if slices.ContainsFunc(value.Changes, proxyRoute) {
		fmt.Fprintln(output, `  proxy(("proxy"))`)
	}
	// Paths between services without a host port grow fastest and say least.
	changes := slices.Clone(value.Changes)
	if len(changes) > maxMermaidEdges {
		slices.SortStableFunc(changes, func(left, right Change) int {
			return cmp.Compare(internalPath(left), internalPath(right))
		})
	}
	edges := 0
	for _, change := range changes {
		if edges == maxMermaidEdges {
			break
		}
		drawn.Reset()
		known := maps.Clone(nodes)
		from, to, label := "host", "", ""
		arrow := "-->"
		switch change.Kind {
		case ChangeHostPortAdded:
			to, label = node(change.Source), "+ "+change.Head
		case ChangeHostPortChanged:
			to, label = node(change.Source), "now "+change.Head
		case ChangeHostPortRemoved:
			to, label, arrow = node(change.Source), "- "+change.Base, "-.->"
		case ChangeHostNetworkAdded:
			to, label = node(change.Source), "+ host network"
		case ChangeHostNetworkRemoved:
			to, label, arrow = node(change.Source), "- host network", "-.->"
		case ChangeSharedNetwork:
			to = node(change.Source)
			from, label = to, "now "+change.Head
		case ChangeProxyRouteAdded, ChangeProxyEntryPointAdded:
			from, to, label = "proxy", node(change.Source), "+ "+change.Head
		case ChangeProxyRouteChanged, ChangeProxyEntryPointChanged:
			from, to, label = "proxy", node(change.Source), "now "+change.Head
		case ChangeProxyRouteRemoved, ChangeProxyEntryPointRemoved:
			from, to, label, arrow = "proxy", node(change.Source), "- "+change.Base, "-.->"
		case ChangePeerPathAdded:
			from, to, label = node(change.Source), node(change.Target), "+ "+change.Network
		case ChangePeerPathRemoved:
			from, to, label, arrow = node(change.Source), node(change.Target), "- "+change.Network, "-.->"
		case ChangeInternalPathAdded:
			from, to, label, arrow = node(change.Source), node(change.Target), "+ "+change.Network, "<-->"
		case ChangeInternalPathRemoved:
			from, to, label, arrow = node(change.Source), node(change.Target), "- "+change.Network, "<-.->"
		case ChangePeerPathExposed:
			from, to, label = node(change.Source), node(change.Target), "now exposed: "+change.Network
		case ChangePeerPathUnexposed:
			from, to, label, arrow = node(change.Source), node(change.Target), "no longer exposed: "+change.Network, "-.->"
		}
		fmt.Fprintf(&drawn, "  %s %s|\"%s\"| %s\n", from, arrow, mermaidText(label), to)
		if output.Len()+drawn.Len() > maxMermaidBytes {
			nodes = known
			continue
		}
		output.WriteString(drawn.String())
		edges++
	}
	if edges < len(changes) {
		fmt.Fprintf(output, "  more[\"%d more changes are not drawn. See another report format.\"]\n", len(changes)-edges)
	}
	flagged := make(map[string]bool)
	for _, finding := range value.Findings {
		if id := nodes[finding.Service]; id != "" && !flagged[id] {
			flagged[id] = true
			fmt.Fprintf(output, "  class %s finding\n", id)
		}
	}
	if len(flagged) > 0 {
		fmt.Fprintln(output, "  classDef finding stroke:#d97706,stroke-width:3px")
	}
}

func internalPath(change Change) int {
	if change.Kind == ChangeInternalPathAdded || change.Kind == ChangeInternalPathRemoved {
		return 1
	}
	return 0
}

// mermaidText encodes the characters that could end a quoted label or start markup.
func mermaidText(value string) string {
	return strings.NewReplacer(
		"#", "#35;", "\"", "#34;", "<", "#60;", ">", "#62;", "`", "#96;", "&", "#38;",
	).Replace(singleLine(value))
}
