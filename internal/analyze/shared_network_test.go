package analyze

import (
	"slices"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func sharedNetworkServices() (vpn, app, db graph.Service) {
	vpn = graph.Service{
		Name: "vpn", Image: "example/vpn", Networks: []string{"default"},
		Bindings: []graph.Binding{{Published: "8080", Target: 80}},
	}
	app = graph.Service{Name: "app", Image: "example/app", NetworkOwner: "vpn"}
	db = graph.Service{Name: "db", Image: "postgres:17", Networks: []string{"default"}}
	return vpn, app, db
}

func TestCompareReportsSharedNetworkChanges(t *testing.T) {
	vpn, app, _ := sharedNetworkServices()
	vpn.Networks, vpn.Bindings = []string{"tunnel"}, nil
	alone := graph.Service{Name: "app", Image: "example/app", Networks: []string{"default"}}
	renamed := app
	renamed.NetworkOwner = "tunnel"
	renamedVPN := vpn
	renamedVPN.Name = "tunnel"
	published := vpn
	published.Bindings = []graph.Binding{{Published: "8080", Target: 80}}
	const (
		own     = "its own network settings"
		joined  = "the network of vpn"
		meaning = "`app` and `vpn` can connect to each other over localhost, and `app` has no network isolation from it."
	)

	tests := map[string]struct {
		base, head graph.Revision
		want       []report.Change
	}{
		"joined": {
			base: normalizedRevision(vpn, alone), head: normalizedRevision(vpn, app),
			want: []report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Base: own, Head: joined,
				Note: meaning + " `vpn` publishes no host port."}},
		},
		"joined a published network": {
			base: normalizedRevision(published, alone), head: normalizedRevision(published, app),
			want: []report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Base: own, Head: joined,
				Note: meaning + " `vpn` publishes `*:8080->80/tcp`, which leads to whichever of them listens on the container port."}},
		},
		"left": {
			base: normalizedRevision(vpn, app), head: normalizedRevision(vpn, alone),
			want: []report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Base: joined, Head: own,
				Note: "`app` no longer shares localhost or published ports with `vpn`."}},
		},
		"removed": {
			base: normalizedRevision(vpn, app), head: normalizedRevision(vpn),
			want: []report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Base: joined, Head: "service absent"}},
		},
		"added with its owner": {
			base: normalizedRevision(vpn), head: normalizedRevision(vpn, app),
			want: []report.Change{{Kind: report.ChangeSharedNetwork, Source: "app", Base: "service absent", Head: joined,
				Note: meaning + " `vpn` publishes no host port."}},
		},
		"unchanged":     {base: normalizedRevision(vpn, app), head: normalizedRevision(vpn, app), want: nil},
		"owner renamed": {base: normalizedRevision(vpn, app), head: normalizedRevision(renamedVPN, renamed), want: nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var got []report.Change
			for _, change := range Compare(test.base, test.head).Changes {
				if change.Kind == report.ChangeSharedNetwork {
					got = append(got, change)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("changes = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestCompareFindingsForSharedNetworks(t *testing.T) {
	vpn, app, db := sharedNetworkServices()
	alone := graph.Service{Name: "app", Image: "example/app", Networks: []string{"front"}}
	closed := vpn
	closed.Bindings = nil
	isolated := vpn
	isolated.Networks = []string{"tunnel"}
	onHost := graph.Service{Name: "vpn", Image: "example/vpn", HostNetwork: true}
	withPort := alone
	withPort.Bindings = vpn.Bindings
	withSocket := app
	withSocket.Mounts = []graph.Mount{{Type: "bind", Source: "/var/run/docker.sock", Target: "/var/run/docker.sock"}}

	type found struct{ rule, service, confidence string }
	tests := map[string]struct {
		base, head graph.Revision
		want       []found
		impact     string
	}{
		"port moved to the owner": {
			base: normalizedRevision(closed, withPort), head: normalizedRevision(vpn, app),
		},
		"owner publishes a port": {
			base: normalizedRevision(closed, app), head: normalizedRevision(vpn, app),
			want: []found{{ruleNewHostPort, "vpn", "high"}}, impact: "`app` uses the same network, so the port may lead there instead.",
		},
		"joined service gains the socket": {
			base: normalizedRevision(vpn, app), head: normalizedRevision(vpn, withSocket),
			want: []found{{ruleSensitiveHost, "app", "medium"}}, impact: "`app` uses the network of `vpn`, so a port that `vpn` publishes leads to it only if it listens on that container port.",
		},
		"joined a network with a database": {
			base: normalizedRevision(vpn, alone, db), head: normalizedRevision(vpn, app, db),
			want: []found{{ruleDataService, "app", "medium"}}, impact: "leads to it only if",
		},
		"owner reaches the database": {
			base: normalizedRevision(isolated, app, db), head: normalizedRevision(vpn, app, db),
			want: []found{{ruleDataService, "vpn", "medium"}}, impact: "`app` uses the same network",
		},
		"owner moves to the host network": {
			base: normalizedRevision(closed, app), head: normalizedRevision(onHost, app),
			want: []found{{ruleHostNetwork, "vpn", "high"}}, impact: "`app` uses the same network, so it is on the host network too.",
		},
		"joined a service on the host network": {
			base: normalizedRevision(onHost, alone), head: normalizedRevision(onHost, app),
			want: []found{{ruleHostNetwork, "app", "high"}}, impact: "open on the host itself",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			findings := Compare(test.base, test.head).Findings
			var got []found
			for _, finding := range findings {
				got = append(got, found{finding.RuleID, finding.Service, finding.Confidence})
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("findings = %v, want %v", got, test.want)
			}
			if len(findings) > 0 && !strings.Contains(strings.Join(findings[0].Impact, "\n"), test.impact) {
				t.Fatalf("impact = %q, want it to contain %q", findings[0].Impact, test.impact)
			}
		})
	}
}
