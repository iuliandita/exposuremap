package analyze

import (
	"slices"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestCompareReportsEntryPointChanges(t *testing.T) {
	proxy := func(entries ...graph.EntryPoint) graph.Revision {
		return normalizedRevision(graph.Service{
			Name: "proxy", Image: "traefik", Networks: []string{"edge"}, EntryPoints: entries,
			Bindings: []graph.Binding{{Published: "8443", Target: 443}},
		})
	}
	secure := graph.EntryPoint{Name: "websecure", Port: "443", Protocol: "tcp", TLS: true}
	plain := graph.EntryPoint{Name: "websecure", Port: "443", Protocol: "tcp"}
	admin := graph.EntryPoint{Name: "admin", Port: "9000", Protocol: "tcp"}
	tests := map[string]struct {
		base, head graph.Revision
		want       []report.Change
	}{
		"unchanged": {proxy(secure), proxy(secure), []report.Change{}},
		"added": {proxy(), proxy(admin), []report.Change{{
			Kind: report.ChangeProxyEntryPointAdded, Source: "proxy", Base: "entrypoint admin not configured by flags",
			Head: "entrypoint admin on port 9000/tcp", Note: "Entrypoint `admin` of `proxy` has no published host port."}}},
		"lost TLS": {proxy(secure), proxy(plain), []report.Change{{
			Kind: report.ChangeProxyEntryPointChanged, Source: "proxy", Base: "entrypoint websecure on port 443/tcp; TLS",
			Head: "entrypoint websecure on port 443/tcp", Note: "Entrypoint `websecure` of `proxy` is published on the host as `*:8443->443/tcp`."}}},
		"removed": {proxy(secure), proxy(), []report.Change{{
			Kind: report.ChangeProxyEntryPointRemoved, Source: "proxy", Base: "entrypoint websecure on port 443/tcp; TLS",
			Head: "entrypoint websecure not configured by flags",
			Note: "Routers that name this entrypoint no longer have it. It served TLS. Traefik may still use built-in defaults or a configuration file."}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := Compare(test.base, test.head); !slices.Equal(got.Changes, test.want) || len(got.Findings) != 0 {
				t.Fatalf("analysis = %#v, want changes %#v", got, test.want)
			}
		})
	}
}

func TestRouteNotesNameThePublishedEntryPoint(t *testing.T) {
	entry := graph.EntryPoint{Name: "pg", Port: "5432", Protocol: "tcp"}
	route := graph.Route{Router: "tcp/pg", Rule: "HostSNI(`*`)", EntryPoints: []string{"pg"}}
	proxy := graph.Service{Name: "proxy", Networks: []string{"edge"}, EntryPoints: []graph.EntryPoint{entry}, Bindings: []graph.Binding{{Published: "5432", Target: 5432}}}
	near := graph.Service{Name: "db", Networks: []string{"edge"}}
	far := graph.Service{Name: "db", Networks: []string{"data"}}
	want := []string{"Entrypoint `pg` of `proxy` is published on the host as `*:5432->5432/tcp`."}
	if got := routeEntryPointNotes(normalizedRevision(proxy, near), "db", route); !slices.Equal(got, want) {
		t.Errorf("shared network: notes = %q, want %q", got, want)
	}
	if got := routeEntryPointNotes(normalizedRevision(proxy, far), "db", route); len(got) != 0 {
		t.Errorf("no shared network: notes = %q, want none", got)
	}
}
