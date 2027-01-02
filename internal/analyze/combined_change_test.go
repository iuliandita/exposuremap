package analyze

import (
	"slices"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestCompareKeepsProxiesWithTheSameRouteApart(t *testing.T) {
	project := func(first, second []string) graph.Revision {
		route := func(proxy string, guards []string) graph.Route {
			return graph.Route{Proxy: proxy, Router: "caddy/a.test", Rule: "all requests", Middlewares: guards}
		}
		return normalizedRevision(
			graph.Service{Name: "inner", Image: "caddy", Networks: []string{"default"}},
			graph.Service{Name: "outer", Image: "caddy", Networks: []string{"default"}, Bindings: []graph.Binding{{Published: "80", Target: 80}}},
			graph.Service{Name: "web", Image: "app", Networks: []string{"default"}, Routes: []graph.Route{route("inner", first), route("outer", second)}},
		)
	}
	guard := []string{"basic_auth"}
	for name, head := range map[string]graph.Revision{"first": project(guard, nil), "second": project(nil, guard)} {
		t.Run(name, func(t *testing.T) {
			if changes := Compare(project(nil, nil), head).Changes; len(changes) != 1 || changes[0].Kind != report.ChangeProxyRouteChanged {
				t.Fatalf("changes = %#v, want one changed route", changes)
			}
		})
	}
	t.Run("both, in a stable order", func(t *testing.T) {
		want := Compare(project(nil, nil), project(guard, guard)).Changes
		if len(want) != 2 || want[0].Note == want[1].Note {
			t.Fatalf("changes = %#v, want two that differ in their notes", want)
		}
		for range 50 {
			if got := Compare(project(nil, nil), project(guard, guard)).Changes; !slices.Equal(got, want) {
				t.Fatalf("changes = %#v, want %#v", got, want)
			}
		}
	})
}

func TestCompareReportsPortAddedNextToWidenedPort(t *testing.T) {
	service := func(bindings ...graph.Binding) graph.Revision {
		return normalizedRevision(graph.Service{Name: "web", Bindings: bindings})
	}
	binding := func(host, published string) graph.Binding {
		return graph.Binding{HostIP: host, Published: published, Target: 80}
	}
	for name, test := range map[string]struct {
		base, head graph.Revision
		want       []string
	}{
		"widened and added": {
			service(binding("127.0.0.1", "8080")),
			service(binding("", "8080"), binding("127.0.0.1", "8081")), []string{ruleNewHostPort, ruleBindWidened},
		},
		"narrowed and moved": {
			service(binding("", "8080")),
			service(binding("127.0.0.1", "8080"), binding("", "8081")), nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, finding := range Compare(test.base, test.head).Findings {
				got = append(got, finding.RuleID)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("rules = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompareNotesSharedHostNetwork(t *testing.T) {
	vpn := graph.Service{Name: "vpn", HostNetwork: true}
	joined := graph.Service{Name: "app", NetworkOwner: "vpn"}
	route := graph.Route{Proxy: "vpn", Router: "caddy/a.test", Rule: "all requests"}
	detached := graph.Service{Name: "app", HostNetwork: true, Routes: []graph.Route{route}}

	changes := Compare(normalizedRevision(vpn, joined), normalizedRevision(vpn, detached)).Changes
	if len(changes) != 2 {
		t.Fatalf("changes = %#v, want a route and a shared network", changes)
	}
	for _, change := range changes {
		if strings.Contains(change.Note, "share no network") || strings.Contains(change.Note, "no longer shares") {
			t.Errorf("note = %q, but both use the host network", change.Note)
		}
	}
}

func TestComparePeerPathsNamesReplacementNetwork(t *testing.T) {
	project := func(exposed bool, networks ...string) graph.Revision {
		web := graph.Service{Name: "web", Image: "app", Networks: networks}
		if exposed {
			web.Bindings = []graph.Binding{{Published: "80", Target: 80}}
		}
		return normalizedRevision(web, graph.Service{Name: "db", Image: "db", Networks: networks})
	}
	for name, test := range map[string]struct {
		base, head graph.Revision
		want       string
	}{
		"replaced":                  {project(true, "new"), project(false, "old"), "web and db now share old, but"},
		"kept next to an older one": {project(true, "back", "front"), project(false, "a", "front"), "web and db still share front, but"},
	} {
		t.Run(name, func(t *testing.T) {
			changes := Compare(test.base, test.head).Changes
			if !slices.ContainsFunc(changes, func(change report.Change) bool {
				return change.Kind == report.ChangePeerPathUnexposed && strings.HasPrefix(change.Head, test.want)
			}) {
				t.Fatalf("changes = %#v, want %q", changes, test.want)
			}
		})
	}
}

func TestCompareTreatsOnlyTheDockerSocketAsDockerAccess(t *testing.T) {
	project := func(mounts ...graph.Mount) graph.Revision {
		return normalizedRevision(graph.Service{Name: "web", Bindings: []graph.Binding{{Published: "80", Target: 80}}, Mounts: mounts})
	}
	for source, severity := range map[string]string{"/etc/docs/docker.sock": "medium", "/run/docker.sock": "high"} {
		findings := Compare(project(), project(graph.Mount{Type: "bind", Source: source, Target: "/x"})).Findings
		if len(findings) != 1 || findings[0].Severity != severity ||
			strings.Contains(findings[0].Impact[0], "Docker API") != (severity == "high") {
			t.Errorf("findings for %s = %#v, want severity %s", source, findings, severity)
		}
	}
}

func TestCompareSaysWhenEntryPointIsLoopbackOnly(t *testing.T) {
	project := func(host bool, entries ...graph.EntryPoint) graph.Revision {
		proxy := graph.Service{Name: "proxy", HostNetwork: host, EntryPoints: entries}
		if !host {
			proxy.Bindings = []graph.Binding{{Published: "8088", Target: 8080}}
		}
		return normalizedRevision(proxy)
	}
	entry := graph.EntryPoint{Name: "test", Port: "8080", Protocol: "tcp", Loopback: true}
	for host, want := range map[bool]string{
		false: "Entrypoint `test` of `proxy` listens only on the loopback address inside its container, which a published port does not reach.",
		true:  "Entrypoint `test` of `proxy` listens only on the loopback address of the host.",
	} {
		changes := Compare(project(host), project(host, entry)).Changes
		if len(changes) != 1 || changes[0].Note != want || !strings.Contains(changes[0].Head, "loopback only") {
			t.Errorf("changes = %#v, want note %q", changes, want)
		}
	}
}
