package analyze

import (
	"slices"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestCompareReportsHostPortChanges(t *testing.T) {
	service := func(name string, bindings ...graph.Binding) graph.Service {
		return graph.Service{Name: name, Image: "app", Networks: []string{"default"}, Bindings: bindings}
	}
	wildcard := graph.Binding{Published: "3306", Target: 3306}
	loopback := graph.Binding{HostIP: "127.0.0.1", Published: "3306", Target: 3306}
	moved := graph.Binding{HostIP: "127.0.0.1", Published: "3307", Target: 3306}
	added := func(name, label string) report.Change {
		return report.Change{Kind: report.ChangeHostPortAdded, Source: name, Base: "not published", Head: label}
	}
	removed := func(name, label string) report.Change {
		return report.Change{Kind: report.ChangeHostPortRemoved, Source: name, Base: label, Head: "not published"}
	}
	host := service("db")
	host.HostNetwork = true

	tests := map[string]struct {
		base graph.Revision
		head graph.Revision
		want []report.Change
	}{
		"unchanged": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", wildcard)),
			want: []report.Change{},
		},
		"removed": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db")),
			want: []report.Change{removed("db", "*:3306->3306/tcp")},
		},
		"removed with its service": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(),
			want: []report.Change{removed("db", "*:3306->3306/tcp")},
		},
		"narrowed": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", loopback)),
			want: []report.Change{
				added("db", "127.0.0.1:3306->3306/tcp"),
				removed("db", "*:3306->3306/tcp"),
			},
		},
		"host port renumbered": {
			base: normalizedRevision(service("db", loopback)),
			head: normalizedRevision(service("db", moved)),
			want: []report.Change{
				added("db", "127.0.0.1:3307->3306/tcp"),
				removed("db", "127.0.0.1:3306->3306/tcp"),
			},
		},
		"kept through a rename": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("database", wildcard)),
			want: []report.Change{},
		},
		"host network added": {
			base: normalizedRevision(service("db")),
			head: normalizedRevision(host),
			want: []report.Change{{
				Kind: report.ChangeHostNetworkAdded, Source: "db",
				Base: "isolated from the host network", Head: "shares the host network",
			}},
		},
		"host network removed": {
			base: normalizedRevision(host),
			head: normalizedRevision(service("db")),
			want: []report.Change{{
				Kind: report.ChangeHostNetworkRemoved, Source: "db",
				Base: "shares the host network", Head: "isolated from the host network",
			}},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := Compare(test.base, test.head).Changes; !slices.Equal(got, test.want) {
				t.Fatalf("changes = %#v, want %#v", got, test.want)
			}
		})
	}
}
