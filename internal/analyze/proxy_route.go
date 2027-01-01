package analyze

import (
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type routeKey struct {
	service string
	router  string
}

type declaredRoute struct {
	source string
	label  string
}

// compareProxyRoutes lists changes to the routes that proxy labels declare.
func compareProxyRoutes(base, head graph.Revision) []report.Change {
	const absent = "route not declared"
	baseRoutes := proxyRouteIndex(base, pureServiceRenames(base, head))
	headRoutes := proxyRouteIndex(head, nil)
	changes := make([]report.Change, 0)
	for key, route := range headRoutes {
		before, exists := baseRoutes[key]
		switch {
		case !exists:
			changes = append(changes, report.Change{
				Kind: report.ChangeProxyRouteAdded, Source: route.source, Base: absent, Head: route.label,
			})
		case before.label != route.label:
			changes = append(changes, report.Change{
				Kind: report.ChangeProxyRouteChanged, Source: route.source, Base: before.label, Head: route.label,
			})
		}
	}
	for key, route := range baseRoutes {
		if _, exists := headRoutes[key]; !exists {
			changes = append(changes, report.Change{
				Kind: report.ChangeProxyRouteRemoved, Source: route.source, Base: route.label, Head: absent,
			})
		}
	}
	return changes
}

func proxyRouteIndex(revision graph.Revision, renamed map[string]string) map[routeKey]declaredRoute {
	result := make(map[routeKey]declaredRoute)
	for _, service := range revision.Services {
		for _, route := range service.Routes {
			key := routeKey{service: canonicalServiceName(service.Name, renamed), router: route.Router}
			result[key] = declaredRoute{source: service.Name, label: routeLabel(route)}
		}
	}
	return result
}

func routeLabel(route graph.Route) string {
	label := route.Router + ": " + route.Rule
	if len(route.EntryPoints) > 0 {
		label += "; entrypoints " + strings.Join(route.EntryPoints, ", ")
	}
	if len(route.Middlewares) > 0 {
		label += "; middlewares " + strings.Join(route.Middlewares, ", ")
	}
	return label
}
