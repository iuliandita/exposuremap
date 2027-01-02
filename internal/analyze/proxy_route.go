package analyze

import (
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type routeKey struct {
	service string
	// proxy tells apart two proxies that serve the same route.
	proxy  string
	router string
}

type declaredRoute struct {
	source string
	label  string
	route  graph.Route
}

// compareProxyRoutes lists changes to the routes that proxy labels and Caddyfiles declare. A
// service that swaps one router for another gives one change, because that is
// what a renamed router or a move to newer label syntax looks like. A swap on
// one proxy comes before a move between proxies.
func compareProxyRoutes(base, head graph.Revision) []report.Change {
	unread := unreadProxies(base, head)
	baseRoutes := proxyRouteIndex(base, pureServiceRenames(base, head), unread)
	headRoutes := proxyRouteIndex(head, nil, unread)
	changes := make([]report.Change, 0)
	changed := func(before, after declaredRoute) {
		changes = append(changes, report.Change{
			Kind: report.ChangeProxyRouteChanged, Source: after.source, Base: before.label, Head: after.label,
			Note: changedRouteNote(head, after.source, before.route, after.route),
		})
	}
	for key, route := range headRoutes {
		if before, exists := baseRoutes[key]; exists && before.label != route.label {
			changed(before, route)
		}
	}
	added, removed := unmatchedRouters(headRoutes, baseRoutes), unmatchedRouters(baseRoutes, headRoutes)
	for _, group := range []func(routeKey) routeKey{
		func(key routeKey) routeKey { return routeKey{service: key.service, proxy: key.proxy} },
		func(key routeKey) routeKey { return routeKey{service: key.service} },
	} {
		before, after := groupRouters(removed, group), groupRouters(added, group)
		for key, routers := range after {
			if len(routers) == 1 && len(before[key]) == 1 {
				changed(baseRoutes[before[key][0]], headRoutes[routers[0]])
				delete(added, routers[0])
				delete(removed, before[key][0])
			}
		}
	}
	for key := range added {
		changes = append(changes, report.Change{
			Kind: report.ChangeProxyRouteAdded, Source: headRoutes[key].source,
			Base: "no enabled router " + key.router, Head: headRoutes[key].label,
			Note: addedRouteNote(head, headRoutes[key].source, headRoutes[key].route),
		})
	}
	for key := range removed {
		changes = append(changes, report.Change{
			Kind: report.ChangeProxyRouteRemoved, Source: baseRoutes[key].source,
			Base: baseRoutes[key].label, Head: "no enabled router " + key.router,
			Note: removedRouteNote(baseRoutes[key].source),
		})
	}
	return changes
}

// unmatchedRouters returns the routers that exist only in routes.
func unmatchedRouters(routes, others map[routeKey]declaredRoute) map[routeKey]struct{} {
	result := make(map[routeKey]struct{})
	for key := range routes {
		if _, exists := others[key]; !exists {
			result[key] = struct{}{}
		}
	}
	return result
}

func groupRouters(routers map[routeKey]struct{}, group func(routeKey) routeKey) map[routeKey][]routeKey {
	result := make(map[routeKey][]routeKey)
	for key := range routers {
		result[group(key)] = append(result[group(key)], key)
	}
	return result
}

func proxyRouteIndex(revision graph.Revision, renamed map[string]string, unread map[string]bool) map[routeKey]declaredRoute {
	result := make(map[routeKey]declaredRoute)
	for _, service := range revision.Services {
		for _, route := range service.Routes {
			if unread[canonicalServiceName(route.Proxy, renamed)] {
				continue
			}
			key := routeKey{service: canonicalServiceName(service.Name, renamed), proxy: canonicalServiceName(route.Proxy, renamed), router: route.Router}
			result[key] = declaredRoute{source: service.Name, label: routeLabel(route), route: route}
		}
	}
	return result
}

func routeLabel(route graph.Route) string {
	if route.Proxy != "" {
		return caddyRouteLabel(route)
	}
	label := route.Router + ": " + route.Rule
	if len(route.EntryPoints) > 0 {
		label += "; entrypoints " + strings.Join(route.EntryPoints, ", ")
	}
	if len(route.Middlewares) > 0 {
		label += "; middlewares " + strings.Join(route.Middlewares, ", ")
	}
	return label
}
