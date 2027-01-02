package analyze

import (
	"slices"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestComparePeerPathsTracksReachablePeerSet(t *testing.T) {
	tests := map[string]struct {
		base graph.Revision
		head graph.Revision
		want []report.Change
	}{
		"new peer": {
			base: normalizedRevision(exposedService("gateway", "inbound")),
			head: normalizedRevision(
				exposedService("gateway", "inbound"),
				graph.Service{Name: "dashboard", Networks: []string{"inbound"}},
			),
			want: []report.Change{addedPeerPath("gateway", "inbound", "dashboard")},
		},
		"final shared network removed": {
			base: normalizedRevision(
				exposedService("gateway", "inbound"),
				graph.Service{Name: "dashboard", Networks: []string{"inbound"}},
			),
			head: normalizedRevision(
				exposedService("gateway", "inbound"),
				graph.Service{Name: "dashboard", Networks: []string{"metrics"}},
			),
			want: []report.Change{removedPeerPath("gateway", "inbound", "dashboard")},
		},
		"second network added": {
			base: normalizedRevision(
				exposedService("gateway", "legacy"),
				graph.Service{Name: "dashboard", Networks: []string{"legacy"}},
			),
			head: normalizedRevision(
				exposedService("gateway", "inbound", "legacy"),
				graph.Service{Name: "dashboard", Networks: []string{"inbound", "legacy"}},
			),
			want: []report.Change{},
		},
		"second network removed": {
			base: normalizedRevision(
				exposedService("gateway", "inbound", "legacy"),
				graph.Service{Name: "dashboard", Networks: []string{"inbound", "legacy"}},
			),
			head: normalizedRevision(
				exposedService("gateway", "legacy"),
				graph.Service{Name: "dashboard", Networks: []string{"legacy"}},
			),
			want: []report.Change{},
		},
		"shared network replaced": {
			base: normalizedRevision(
				exposedService("gateway", "legacy"),
				graph.Service{Name: "dashboard", Networks: []string{"legacy"}},
			),
			head: normalizedRevision(
				exposedService("gateway", "inbound"),
				graph.Service{Name: "dashboard", Networks: []string{"inbound"}},
			),
			want: []report.Change{},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := pathChanges(Compare(test.base, test.head).Changes); !slices.Equal(got, test.want) {
				t.Fatalf("changes = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestComparePeerPathsTracksExposureAndServiceLifecycle(t *testing.T) {
	internalSource := graph.Service{Name: "gateway", Networks: []string{"inbound"}}
	exposedSource := exposedService("gateway", "inbound")
	target := graph.Service{Name: "dashboard", Networks: []string{"inbound"}}

	tests := map[string]struct {
		base graph.Revision
		head graph.Revision
		want []report.Change
	}{
		"source becomes exposed": {
			base: normalizedRevision(internalSource, target),
			head: normalizedRevision(exposedSource, target),
			want: []report.Change{exposedPeerPath("gateway", "inbound", "dashboard")},
		},
		"source stops being exposed": {
			base: normalizedRevision(exposedSource, target),
			head: normalizedRevision(internalSource, target),
			want: []report.Change{unexposedPeerPath("gateway", "inbound", "dashboard")},
		},
		"target added": {
			base: normalizedRevision(exposedSource),
			head: normalizedRevision(exposedSource, target),
			want: []report.Change{addedPeerPath("gateway", "inbound", "dashboard")},
		},
		"target removed": {
			base: normalizedRevision(exposedSource, target),
			head: normalizedRevision(exposedSource),
			want: []report.Change{removedPeerPath("gateway", "inbound", "dashboard")},
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := pathChanges(Compare(test.base, test.head).Changes); !slices.Equal(got, test.want) {
				t.Fatalf("changes = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestComparePeerPathsPreservesPathWhenTargetBecomesExposed(t *testing.T) {
	gateway := exposedService("gateway", "inbound")
	base := normalizedRevision(
		gateway,
		graph.Service{Name: "dashboard", Networks: []string{"inbound"}},
	)
	head := normalizedRevision(gateway, exposedService("dashboard", "inbound"))

	want := []report.Change{exposedPeerPath("dashboard", "inbound", "gateway")}
	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, want) {
		t.Fatalf("changes = %#v, want reverse addition without false removal %#v", got, want)
	}
}

func TestComparePeerPathsUsesUniqueRenameIdentity(t *testing.T) {
	dashboard := graph.Service{Name: "dashboard", Networks: []string{"inbound"}}
	tests := map[string]struct {
		base graph.Revision
		head graph.Revision
	}{
		"source": {
			base: normalizedRevision(exposedService("old-gateway", "inbound"), dashboard),
			head: normalizedRevision(exposedService("gateway", "inbound"), dashboard),
		},
		"target": {
			base: normalizedRevision(
				exposedService("gateway", "inbound"),
				graph.Service{Name: "old-dashboard", Networks: []string{"inbound"}},
			),
			head: normalizedRevision(exposedService("gateway", "inbound"), dashboard),
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := pathChanges(Compare(test.base, test.head).Changes); len(got) != 0 {
				t.Fatalf("changes = %#v, want none for unique rename", got)
			}
		})
	}
}

func TestComparePeerPathsLeavesAmbiguousTargetsUnmatched(t *testing.T) {
	gateway := exposedService("gateway", "inbound")
	base := normalizedRevision(
		gateway,
		graph.Service{Name: "old-a", Networks: []string{"inbound"}},
		graph.Service{Name: "old-b", Networks: []string{"inbound"}},
	)
	head := normalizedRevision(
		gateway,
		graph.Service{Name: "new-a", Networks: []string{"inbound"}},
		graph.Service{Name: "new-b", Networks: []string{"inbound"}},
	)
	want := []report.Change{
		addedPeerPath("gateway", "inbound", "new-a"),
		addedPeerPath("gateway", "inbound", "new-b"),
		removedPeerPath("gateway", "inbound", "old-a"),
		removedPeerPath("gateway", "inbound", "old-b"),
	}

	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, want) {
		t.Fatalf("changes = %#v, want %#v", got, want)
	}
}

func TestComparePeerPathsDoesNotCollapseDuplicateSource(t *testing.T) {
	gateway := exposedService("gateway", "inbound")
	dashboard := graph.Service{Name: "dashboard", Networks: []string{"inbound"}}
	base := normalizedRevision(gateway, dashboard)
	head := normalizedRevision(gateway, exposedService("api", "inbound"), dashboard)
	want := []report.Change{
		addedPeerPath("api", "inbound", "dashboard"),
		addedPeerPath("api", "inbound", "gateway"),
		addedPeerPath("gateway", "inbound", "api"),
	}

	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, want) {
		t.Fatalf("changes = %#v, want %#v", got, want)
	}
}

func TestPeerPathOrderingAndRepresentativeNetwork(t *testing.T) {
	source := exposedService("gateway", "zeta", "alpha")
	base := normalizedRevision(source)
	head := normalizedRevision(
		source,
		graph.Service{Name: "z-target", Networks: []string{"zeta", "alpha"}},
		graph.Service{Name: "a-target", Networks: []string{"zeta", "alpha"}},
	)
	wantAdded := []report.Change{
		addedPeerPath("gateway", "alpha", "a-target"),
		addedPeerPath("gateway", "alpha", "z-target"),
	}
	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, wantAdded) {
		t.Fatalf("added changes = %#v, want %#v", got, wantAdded)
	}

	base = normalizedRevision(
		source,
		graph.Service{Name: "dashboard", Networks: []string{"zeta", "alpha"}},
	)
	head = normalizedRevision(source)
	wantRemoved := []report.Change{removedPeerPath("gateway", "alpha", "dashboard")}
	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, wantRemoved) {
		t.Fatalf("removed changes = %#v, want %#v", got, wantRemoved)
	}
}

func TestComparePeerPathsEmitsBothOrderedExposedPaths(t *testing.T) {
	base := normalizedRevision(
		exposedService("api", "api-only"),
		exposedService("gateway", "gateway-only"),
	)
	head := normalizedRevision(
		exposedService("api", "api-only", "shared"),
		exposedService("gateway", "gateway-only", "shared"),
	)
	want := []report.Change{
		addedPeerPath("api", "shared", "gateway"),
		addedPeerPath("gateway", "shared", "api"),
	}

	if got := pathChanges(Compare(base, head).Changes); !slices.Equal(got, want) {
		t.Fatalf("changes = %#v, want %#v", got, want)
	}
}

func TestComparePeerPathsCoexistsWithDataServiceFinding(t *testing.T) {
	gateway := exposedService("gateway", "backend")
	base := normalizedRevision(gateway)
	head := normalizedRevision(
		gateway,
		graph.Service{Name: "db", Image: "postgres:16-alpine", Networks: []string{"backend"}},
	)

	analysis := Compare(base, head)
	wantChanges := []report.Change{addedPeerPath("gateway", "backend", "db")}
	if !slices.Equal(analysis.Changes, wantChanges) {
		t.Fatalf("changes = %#v, want %#v", analysis.Changes, wantChanges)
	}
	if len(analysis.Findings) != 1 || analysis.Findings[0].RuleID != "EM-COMPOSE-005" {
		t.Fatalf("findings = %#v, want one rule 005 finding", analysis.Findings)
	}
}

func TestBlindMissPeerPaths(t *testing.T) {
	base := normalizedRevision(exposedService("traefik", "inbound"))
	head := normalizedRevision(
		exposedService("traefik", "inbound"),
		graph.Service{Name: "grafana", Image: "grafana/grafana", Networks: []string{"inbound"}},
		graph.Service{Name: "prometheus", Image: "prom/prometheus", Networks: []string{"inbound"}},
	)
	want := []report.Change{
		{
			Kind: report.ChangeInternalPathAdded, Source: "grafana", Network: "inbound", Target: "prometheus",
			Base: "no shared network", Head: "grafana <-> inbound <-> prometheus",
		},
		addedPeerPath("traefik", "inbound", "grafana"),
		addedPeerPath("traefik", "inbound", "prometheus"),
	}

	analysis := Compare(base, head)
	if !slices.Equal(analysis.Changes, want) {
		t.Fatalf("changes = %#v, want %#v", analysis.Changes, want)
	}
	if len(analysis.Findings) != 0 {
		t.Fatalf("findings = %#v, want none", analysis.Findings)
	}
}

func addedPeerPath(source, network, target string) report.Change {
	return report.Change{
		Kind:    report.ChangePeerPathAdded,
		Source:  source,
		Network: network,
		Target:  target,
		Base:    "peer path absent",
		Head:    source + " -> " + network + " -> " + target,
	}
}

func removedPeerPath(source, network, target string) report.Change {
	return report.Change{
		Kind:    report.ChangePeerPathRemoved,
		Source:  source,
		Network: network,
		Target:  target,
		Base:    source + " -> " + network + " -> " + target,
		Head:    "peer path absent",
	}
}

func TestCompareFollowsNetworksByDockerName(t *testing.T) {
	revision := func(key, name string, exposed bool) graph.Revision {
		web := graph.Service{Name: "web", Networks: []string{key}}
		if exposed {
			web.Bindings = []graph.Binding{{Published: "80", Target: 80}}
		}
		return graph.Normalize(graph.Revision{
			Complete: true, Services: []graph.Service{web, {Name: "db", Networks: []string{key}}}, NetworkNames: map[string]string{key: name},
		})
	}
	base := revision("lan", "mesh", true)
	for want, head := range map[string]graph.Revision{
		"web and db still share office, but web is no longer host-exposed": revision("office", "mesh", false),
		"web and db now share lan, but web is no longer host-exposed":      revision("lan", "other", false),
	} {
		changes := Compare(base, head).Changes
		if !slices.ContainsFunc(changes, func(change report.Change) bool { return change.Head == want }) {
			t.Errorf("changes = %#v, want %q", changes, want)
		}
	}
}

func exposedPeerPath(source, network, target string) report.Change {
	change := addedPeerPath(source, network, target)
	change.Kind = report.ChangePeerPathExposed
	change.Base = source + " and " + target + " shared " + network + ", but " + source + " was not host-exposed"
	return change
}

func unexposedPeerPath(source, network, target string) report.Change {
	change := removedPeerPath(source, network, target)
	change.Kind = report.ChangePeerPathUnexposed
	change.Head = source + " and " + target + " still share " + network + ", but " + source + " is no longer host-exposed"
	return change
}

// pathChanges keeps the changes whose source is host-exposed.
func pathChanges(changes []report.Change) []report.Change {
	return slices.DeleteFunc(changes, func(change report.Change) bool {
		return !strings.HasPrefix(string(change.Kind), "peer-path-")
	})
}

func TestCompareReportsInternalPaths(t *testing.T) {
	service := func(name string, networks ...string) graph.Service {
		return graph.Service{Name: name, Image: "example/" + name, Networks: networks}
	}
	added := report.Change{
		Kind: report.ChangeInternalPathAdded, Source: "api", Network: "shared", Target: "worker",
		Base: "no shared network", Head: "api <-> shared <-> worker",
	}
	removed := added
	removed.Kind, removed.Base, removed.Head = report.ChangeInternalPathRemoved, added.Head, added.Base

	tests := map[string]struct {
		base, head graph.Revision
		want       []report.Change
	}{
		"network joined": {
			base: normalizedRevision(service("api", "a"), service("worker", "shared")),
			head: normalizedRevision(service("api", "a", "shared"), service("worker", "shared")),
			want: []report.Change{added},
		},
		"network left": {
			base: normalizedRevision(service("api", "shared"), service("worker", "shared")),
			head: normalizedRevision(service("api", "a"), service("worker", "shared")),
			want: []report.Change{removed},
		},
		"service added": {
			base: normalizedRevision(service("api", "shared")),
			head: normalizedRevision(service("api", "shared"), service("worker", "shared")),
			want: []report.Change{added},
		},
		"shared network replaced": {
			base: normalizedRevision(service("api", "old"), service("worker", "old")),
			head: normalizedRevision(service("api", "shared"), service("worker", "shared")),
		},
		"renamed": {
			base: normalizedRevision(service("api", "shared"), graph.Service{Name: "jobs", Image: "example/worker", Networks: []string{"shared"}}),
			head: normalizedRevision(service("api", "shared"), service("worker", "shared")),
		},
		"exposed pair keeps its own change": {
			base: normalizedRevision(service("api", "a"), exposedService("worker", "shared")),
			head: normalizedRevision(service("api", "shared"), exposedService("worker", "shared")),
			want: []report.Change{addedPeerPath("worker", "shared", "api")},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			analysis := Compare(test.base, test.head)
			if !slices.Equal(analysis.Changes, test.want) {
				t.Fatalf("changes = %#v, want %#v", analysis.Changes, test.want)
			}
			if len(analysis.Findings) != 0 {
				t.Fatalf("findings = %#v, want none", analysis.Findings)
			}
		})
	}
}
