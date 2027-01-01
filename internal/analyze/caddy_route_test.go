package analyze

import (
	"slices"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestCompareReportsCaddyRouteChanges(t *testing.T) {
	revision := func(unread bool, routes ...graph.Route) graph.Revision {
		value := graph.Revision{Complete: true, Services: []graph.Service{
			{Name: "caddy", Image: "caddy:2", Networks: []string{"front"}, Bindings: []graph.Binding{{Published: "443", Target: 443}}},
			{Name: "app", Image: "example/app", Networks: []string{"back", "front"}, Routes: routes},
		}}
		if unread {
			value.UnreadProxies = []string{"caddy"}
		}
		return graph.Normalize(value)
	}
	route := func(rule string, guards ...string) graph.Route {
		return graph.Route{Proxy: "caddy", Router: "caddy/a.test", Rule: rule, Middlewares: guards}
	}
	labels := graph.Route{Router: "http/app", Rule: "Host(`a.test`)"}
	const where = "`caddy` is published on the host as `*:443->443/tcp`. If `app` is compromised, it can connect to 1 service on a shared network: `caddy`."
	const open = "No recognized directive in the Caddyfile can reject a request before it is proxied."
	const unread = "routes of Caddy service caddy were not compared: its Caddyfile is missing from the project or uses unsupported syntax"

	tests := map[string]struct {
		base, head  graph.Revision
		want        []report.Change
		diagnostics []string
	}{
		"added": {
			base: revision(false), head: revision(false, route("all requests")),
			want: []report.Change{{Kind: report.ChangeProxyRouteAdded, Source: "app",
				Base: "no enabled router caddy/a.test", Head: "caddy/a.test: all requests",
				Note: "`caddy` sends matching requests to `app`, even when `app` has no host port. " + open + " " + where}},
		},
		"guard removed": {
			base: revision(false, route("all requests", "basic_auth")), head: revision(false, route("all requests")),
			want: []report.Change{{Kind: report.ChangeProxyRouteChanged, Source: "app",
				Base: "caddy/a.test: all requests; guards basic_auth", Head: "caddy/a.test: all requests",
				Note: "No longer applied before the proxy: `basic_auth`. " + open + " " + where}},
		},
		"rule changed and guard added": {
			base: revision(false, route("path /a")), head: revision(false, route("path /b", "forward_auth auth:80")),
			want: []report.Change{{Kind: report.ChangeProxyRouteChanged, Source: "app",
				Base: "caddy/a.test: path /a", Head: "caddy/a.test: path /b; guards forward_auth auth:80",
				Note: "The route now matches a different set of requests. Now applied before the proxy: `forward_auth auth:80`. " + where}},
		},
		"unread base is not an added route": {
			base: revision(true), head: revision(false, route("all requests")), diagnostics: []string{unread},
		},
		"unread head is not a removed route": {
			base: revision(false, route("all requests")), head: revision(true), diagnostics: []string{unread},
		},
		"label routes stay when the Caddyfile is unread": {
			base: revision(true, labels), head: revision(true),
			want: []report.Change{{Kind: report.ChangeProxyRouteRemoved, Source: "app",
				Base: "http/app: Host(`a.test`)", Head: "no enabled router http/app", Note: "This router no longer sends requests to `app`."}},
			diagnostics: []string{unread},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got := Compare(test.base, test.head)
			if !slices.Equal(got.Changes, test.want) {
				t.Errorf("changes = %#v, want %#v", got.Changes, test.want)
			}
			if !slices.Equal(got.Diagnostics, test.diagnostics) {
				t.Errorf("diagnostics = %q, want %q", got.Diagnostics, test.diagnostics)
			}
		})
	}
}
