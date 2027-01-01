package analyze

import (
	"slices"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
)

func TestCompareExplainsFindingImpact(t *testing.T) {
	const (
		anyAddress   = "The port is open on every host address: any machine with a route to the host can connect, unless a firewall outside this file blocks it."
		loopbackOnly = "Only processes on the host and containers on the host network can connect to its published port."
		dockerAPI    = "Access to the Docker API allows starting a container that mounts the whole host filesystem. A compromise of this service normally means root on the host. A read-only mount does not restrict API requests."
	)
	loopback := graph.Binding{HostIP: "127.0.0.1", Published: "8080", Target: 80}
	wildcard := graph.Binding{Published: "8080", Target: 80}
	socket := graph.Mount{Type: "bind", Source: "/var/run/docker.sock", Target: "/var/run/docker.sock", ReadOnly: true}
	web := graph.Service{Name: "web", Networks: []string{"app"}}
	with := func(edit func(*graph.Service)) graph.Service {
		service := web
		edit(&service)
		return service
	}
	peers := []graph.Service{
		{Name: "cache", Networks: []string{"app"}},
		{Name: "db", Image: "postgres:16", Networks: []string{"app"}},
		{Name: "proxy", Networks: []string{"app"}, Bindings: []graph.Binding{{Published: "443", Target: 443}}},
		{Name: "other", Networks: []string{"separate"}, Bindings: []graph.Binding{{HostIP: "127.0.0.1", Published: "9000", Target: 9000}}},
	}
	peerImpact := "If `web` is compromised, it can connect to 3 services on shared networks: `cache` (no host port), `db` (data service, no host port), `proxy`."
	tests := map[string]struct {
		base, head graph.Service
		ruleID     string
		severity   string
		want       []string
	}{
		"new wildcard port": {
			base: web, head: with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleNewHostPort, severity: "medium", want: []string{anyAddress, peerImpact},
		},
		"new port on a service that controls the host": {
			base:   with(func(s *graph.Service) { s.Mounts = []graph.Mount{socket} }),
			head:   with(func(s *graph.Service) { s.Mounts = []graph.Mount{socket}; s.Bindings = []graph.Binding{loopback} }),
			ruleID: ruleNewHostPort, severity: "medium", want: []string{loopbackOnly, peerImpact, dockerAPI},
		},
		"widened binding": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleBindWidened, severity: "high", want: []string{anyAddress, peerImpact},
		},
		"host network": {
			base: web, head: with(func(s *graph.Service) { s.Networks = nil; s.HostNetwork = true }),
			ruleID: ruleHostNetwork, severity: "high", want: []string{
				"Every port its processes open is open on the host itself, with or without a `ports` entry.",
				"It can connect to anything that listens on the host's loopback address, including the loopback-only ports of `other`.",
			},
		},
		"docker socket": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback}; s.Mounts = []graph.Mount{socket} }),
			ruleID: ruleSensitiveHost, severity: "high", want: []string{dockerAPI, loopbackOnly},
		},
		"privileged": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard}; s.Privileged = true }),
			ruleID: ruleSensitiveHost, severity: "high", want: []string{
				"Privileged mode gives the container all capabilities and access to the host's devices. A compromise of this service normally means root on the host.",
				anyAddress,
			},
		},
		"data path behind a loopback port": {
			base:   with(func(s *graph.Service) { s.Networks = nil; s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			ruleID: ruleDataService, severity: "medium", want: []string{
				"`db` has no host port. `web` is now a way to reach it from outside its networks.", loopbackOnly, peerImpact,
			},
		},
		"data path behind an open port": {
			base:   with(func(s *graph.Service) { s.Networks = nil; s.Bindings = []graph.Binding{wildcard} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleDataService, severity: "high", want: []string{
				"`db` has no host port. `web` is now a way to reach it from outside its networks.", anyAddress, peerImpact,
			},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			base := normalizedRevision(append(slices.Clone(peers), test.base)...)
			head := normalizedRevision(append(slices.Clone(peers), test.head)...)
			findings := findingsForRule(Compare(base, head).Findings, test.ruleID)
			if len(findings) != 1 {
				t.Fatalf("findings = %#v, want one %s", findings, test.ruleID)
			}
			if findings[0].Severity != test.severity {
				t.Errorf("severity = %q, want %q", findings[0].Severity, test.severity)
			}
			if !slices.Equal(findings[0].Impact, test.want) {
				t.Errorf("impact =\n%q\nwant\n%q", findings[0].Impact, test.want)
			}
		})
	}
}

func TestPeerImpactLimitsTheList(t *testing.T) {
	services := []graph.Service{{Name: "web", Networks: []string{"app"}}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		services = append(services, graph.Service{Name: name, Networks: []string{"app"}})
	}
	head := normalizedRevision(services...)
	web := serviceIndex(head)["web"]
	want := "If `web` is compromised, it can connect to 7 services on shared networks: `a` (no host port), `b` (no host port), `c` (no host port), `d` (no host port), `e` (no host port) and 2 more."
	if got := peerImpact(head, web); !slices.Equal(got, []string{want}) {
		t.Fatalf("peerImpact() = %q", got)
	}
}
