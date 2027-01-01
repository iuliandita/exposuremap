package analyze

import (
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
)

func TestProxyRouteChangesExplainTheirMeaning(t *testing.T) {
	const (
		reach  = "If a Traefik proxy picks up this router, matching requests can reach `app` even without a host port."
		peers  = " If `app` is compromised, it can connect to 1 service on a shared network: `db` (data service, no host port)."
		noneMW = " It names no middleware."
	)
	route := func(rule string, entrypoint string, middlewares ...string) []graph.Route {
		return []graph.Route{{Router: "http/app", Rule: rule, EntryPoints: []string{entrypoint}, Middlewares: middlewares}}
	}
	guarded := route("Host(`a`)", "web", "login@file")
	tests := map[string]struct {
		base, head []graph.Route
		want       string
	}{
		"added guarded":      {nil, guarded, reach + " The router names the middlewares `login@file`." + peers},
		"added open":         {nil, route("Host(`a`)", "web"), reach + noneMW + peers},
		"added with unknown": {nil, route("Host(`${DOMAIN}`)", "web", "x"), reach + " The router names the middlewares `x`. The rule contains a variable without a value, so the matched hosts are unknown." + peers},
		"removed":            {guarded, nil, "This router no longer sends requests to `app`."},
		"lost middleware":    {guarded, route("Host(`a`)", "web"), "The router no longer names the middlewares `login@file`." + noneMW + peers},
		"gained middleware":  {route("Host(`a`)", "web"), guarded, "The router now names the middlewares `login@file`." + peers},
		"quotes label text":  {route("Host(`a`)", "web", "`[x](y)"), route("Host(`a`)", "web"), "The router no longer names the middlewares `'[x](y)`." + noneMW + peers},
		"new order":          {route("Host(`a`)", "web", "x", "y"), route("Host(`a`)", "web", "y", "x"), "The router now names its middlewares in a different order." + peers},
		"replaced":           {[]graph.Route{{Router: "frontend", Rule: "Host:a"}}, guarded, "One router replaces another, for example by a rename or a move to newer label syntax. Compare the rules to see whether they match the same requests. The router now listens on different proxy entrypoints. The router now names the middlewares `login@file`." + peers},
		"new rule":           {guarded, route("Host(`b`)", "web", "login@file"), "The router now matches a different set of requests." + peers},
		"new entrypoint":     {guarded, route("Host(`a`)", "lan", "login@file"), "The router now listens on different proxy entrypoints." + peers},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			revision := func(routes []graph.Route) graph.Revision {
				return normalizedRevision(
					graph.Service{Name: "app", Image: "app", Networks: []string{"data"}, Routes: routes},
					graph.Service{Name: "db", Image: "postgres:16", Networks: []string{"data"}},
				)
			}
			changes := Compare(revision(test.base), revision(test.head)).Changes
			if len(changes) != 1 || changes[0].Note != test.want {
				t.Fatalf("changes = %#v\nwant note %q", changes, test.want)
			}
		})
	}
}
