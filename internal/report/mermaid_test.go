package report_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/report"
)

func TestRenderMermaid(t *testing.T) {
	tests := map[string]struct {
		value report.Report
		want  string
	}{
		"changes": {
			value: report.Complete([]report.Change{
				{Kind: report.ChangeHostPortAdded, Source: "web", Head: "*:80->80/tcp"},
				{Kind: report.ChangePeerPathRemoved, Source: "web", Network: "a\"]; x", Target: "db"},
			}, []report.Finding{{RuleID: "EM-COMPOSE-001", Service: "web"}, {RuleID: "EM-COMPOSE-002", Service: "web"}}),
			want: `flowchart LR
  host(("host"))
  s1["web"]
  host -->|"+ *:80-#62;80/tcp"| s1
  s2["db"]
  s1 -.->|"- a#34;]; x"| s2
  class s1 finding
  classDef finding stroke:#d97706,stroke-width:3px
`,
		},
		"path change only": {
			value: report.Complete([]report.Change{{Kind: report.ChangePeerPathAdded, Source: "web", Network: "app", Target: "db"}}, nil),
			want:  "flowchart LR\n  s1[\"web\"]\n  s2[\"db\"]\n  s1 -->|\"+ app\"| s2\n",
		},
		"internal paths": {
			value: report.Complete([]report.Change{
				{Kind: report.ChangeInternalPathAdded, Source: "api", Network: "app", Target: "db"},
				{Kind: report.ChangeInternalPathRemoved, Source: "api", Network: "old", Target: "db"},
			}, nil),
			want: "flowchart LR\n  s1[\"api\"]\n  s2[\"db\"]\n  s1 <-->|\"+ app\"| s2\n  s1 <-.->|\"- old\"| s2\n",
		},
		"host port changed": {
			value: report.Complete([]report.Change{{Kind: report.ChangeHostPortChanged, Source: "web", Base: "*:80->80/tcp", Head: "*:81->80/tcp"}}, nil),
			want:  "flowchart LR\n  host((\"host\"))\n  s1[\"web\"]\n  host -->|\"now *:81-#62;80/tcp\"| s1\n",
		},
		"shared network": {
			value: report.Complete([]report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Head: "the network of vpn"}}, nil),
			want:  "flowchart LR\n  s1[\"app\"]\n  s1 -->|\"now the network of vpn\"| s1\n",
		},
		"proxy route": {
			value: report.Complete([]report.Change{{Kind: report.ChangeProxyRouteRemoved, Source: "web", Base: "http/web: Host(`a`)"}}, nil),
			want:  "flowchart LR\n  proxy((\"proxy\"))\n  s1[\"web\"]\n  proxy -.->|\"- http/web: Host(#96;a#96;)\"| s1\n",
		},
		"no changes": {
			value: report.Complete(nil, nil),
			want:  "flowchart LR\n  note[\"No observed host-port, proxy-route, or peer-path changes.\"]\n",
		},
		"incomplete": {
			value: report.Incomplete("head: unsupported"),
			want:  "flowchart LR\n  note[\"Analysis is incomplete. No changes were evaluated.\"]\n",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			if err := report.RenderMermaid(&output, test.value); err != nil {
				t.Fatalf("RenderMermaid() error = %v", err)
			}
			if output.String() != test.want {
				t.Fatalf("output =\n%s\nwant\n%s", output.String(), test.want)
			}
		})
	}
}

func TestRenderMermaidStaysWithinTheLimitsOfMermaid(t *testing.T) {
	changes := func(count int, network string) []report.Change {
		var result []report.Change
		for index := range count {
			result = append(result, report.Change{
				Kind: report.ChangeInternalPathAdded, Source: fmt.Sprintf("a%d", index), Network: network, Target: "b",
			})
		}
		return append(result, report.Change{Kind: report.ChangePeerPathAdded, Source: "web", Network: "last", Target: "z"})
	}
	tests := map[string]struct {
		changes []report.Change
		left    string
	}{
		"few":  {changes: changes(499, "x")},
		"many": {changes: changes(600, "x"), left: "101 more changes are not drawn"},
		"one long": {changes: append([]report.Change{
			{Kind: report.ChangePeerPathAdded, Source: "new", Network: strings.Repeat("n", 60_000), Target: "z"},
			{Kind: report.ChangePeerPathAdded, Source: "new", Network: "short", Target: "z"},
		}, changes(3, "x")...), left: "1 more changes are not drawn"},
		"long text": {changes: changes(450, strings.Repeat("n", 200)), left: "more changes are not drawn"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var output strings.Builder
			if err := report.RenderMermaid(&output, report.Complete(test.changes, nil)); err != nil {
				t.Fatal(err)
			}
			text := output.String()
			if edges := strings.Count(text, "|\""); edges > 500 || len(text) > 50_000 {
				t.Fatalf("%d edges and %d bytes, want at most 500 and 50000", edges, len(text))
			}
			if strings.Contains(text, "more[") != (test.left != "") || !strings.Contains(text, test.left) {
				t.Fatalf("note is wrong, want %q: %s", test.left, text[max(0, len(text)-300):])
			}
			if name == "one long" && !strings.Contains(text, `["new"]`) {
				t.Fatalf("a drawn service has no name: %s", text)
			}
			if name != "long text" && !strings.Contains(text, "+ last") {
				t.Fatal("the path to an exposed service is not drawn")
			}
		})
	}
}
