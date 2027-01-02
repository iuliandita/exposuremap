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
	changed := func(name, before, after, note string) report.Change {
		return report.Change{Kind: report.ChangeHostPortChanged, Source: name, Base: before, Head: after, Note: note}
	}
	const (
		everywhere = "The port is bound on all host interfaces. Other machines may be able to connect, depending on routing and firewalls that this file does not show."
		hostOnly   = "Only processes on the host and containers on the host network can connect to its published port."
		renumbered = "The host port changed and the host address did not."
	)
	host := service("db")
	host.HostNetwork = true

	web := service("web")
	web.Networks = []string{"front"}
	publicWeb := service("web", wildcard)
	publicWeb.Networks = web.Networks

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
				changed("db", "*:3306->3306/tcp", "127.0.0.1:3306->3306/tcp",
					"The host address changed. Other machines can no longer connect at the old address. "+hostOnly),
			},
		},
		"widened": {
			base: normalizedRevision(service("db", loopback)),
			head: normalizedRevision(service("db", wildcard)),
			want: []report.Change{
				changed("db", "127.0.0.1:3306->3306/tcp", "*:3306->3306/tcp",
					"The host address changed. The old address accepted connections only from the host. "+everywhere),
			},
		},
		"address and port changed": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", moved)),
			want: []report.Change{
				changed("db", "*:3306->3306/tcp", "127.0.0.1:3307->3306/tcp",
					"The host address and the host port changed. Other machines can no longer connect at the old address. "+hostOnly),
			},
		},
		"container port changed": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", graph.Binding{Published: "3306", Target: 5432})),
			want: []report.Change{
				changed("db", "*:3306->3306/tcp", "*:3306->5432/tcp",
					"The same host port now leads to container port 5432 instead of 3306. "+everywhere),
			},
		},
		"closest pair first": {
			base: normalizedRevision(service("db", wildcard, moved)),
			head: normalizedRevision(service("db", loopback, graph.Binding{HostIP: "127.0.0.1", Published: "3308", Target: 3306})),
			want: []report.Change{
				changed("db", "*:3306->3306/tcp", "127.0.0.1:3306->3306/tcp",
					"The host address changed. Other machines can no longer connect at the old address. "+hostOnly),
				changed("db", "127.0.0.1:3307->3306/tcp", "127.0.0.1:3308->3306/tcp", renumbered+" "+hostOnly),
			},
		},
		"ambiguous split stays separate": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", loopback, graph.Binding{HostIP: "192.0.2.1", Published: "3306", Target: 3306})),
			want: []report.Change{
				added("db", "127.0.0.1:3306->3306/tcp"),
				added("db", "192.0.2.1:3306->3306/tcp"),
				removed("db", "*:3306->3306/tcp"),
			},
		},
		"another loopback address": {
			base: normalizedRevision(service("db", loopback)),
			head: normalizedRevision(service("db", graph.Binding{HostIP: "127.0.0.42", Published: "3306", Target: 3306})),
			want: []report.Change{
				changed("db", "127.0.0.1:3306->3306/tcp", "127.0.0.42:3306->3306/tcp", "The host address changed. "+hostOnly),
			},
		},
		"same port on two loopback addresses": {
			base: normalizedRevision(service("db", loopback, graph.Binding{HostIP: "127.0.0.2", Published: "3306", Target: 3307})),
			head: normalizedRevision(service("db", graph.Binding{HostIP: "127.0.0.1", Published: "3306", Target: 90},
				graph.Binding{HostIP: "127.0.0.2", Published: "3306", Target: 91})),
			want: []report.Change{
				changed("db", "127.0.0.1:3306->3306/tcp", "127.0.0.1:3306->90/tcp",
					"The same host port now leads to container port 90 instead of 3306. "+hostOnly),
				changed("db", "127.0.0.2:3306->3307/tcp", "127.0.0.2:3306->91/tcp",
					"The same host port now leads to container port 91 instead of 3307. "+hostOnly),
			},
		},
		"ephemeral ports are not the same host port": {
			base: normalizedRevision(service("db", graph.Binding{Target: 80})),
			head: normalizedRevision(service("db", graph.Binding{Target: 5432})),
			want: []report.Change{
				added("db", "*:ephemeral->5432/tcp"),
				removed("db", "*:ephemeral->80/tcp"),
			},
		},
		"another protocol stays separate": {
			base: normalizedRevision(service("db", wildcard)),
			head: normalizedRevision(service("db", graph.Binding{Published: "3306", Target: 3306, Protocol: "udp"})),
			want: []report.Change{
				added("db", "*:3306->3306/udp"),
				removed("db", "*:3306->3306/tcp"),
			},
		},
		"moved to another service": {
			base: normalizedRevision(service("db", wildcard), web),
			head: normalizedRevision(service("db"), publicWeb),
			want: []report.Change{
				added("web", "*:3306->3306/tcp"),
				removed("db", "*:3306->3306/tcp"),
			},
		},
		"host port renumbered": {
			base: normalizedRevision(service("db", loopback)),
			head: normalizedRevision(service("db", moved)),
			want: []report.Change{
				changed("db", "127.0.0.1:3306->3306/tcp", "127.0.0.1:3307->3306/tcp", renumbered+" "+hostOnly),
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
