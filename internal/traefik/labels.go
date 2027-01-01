// Package traefik reads proxy routes from Traefik container labels.
package traefik

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
)

// Routes returns the routes the labels declare, sorted by router. Only labels
// count: it cannot see whether a proxy runs, or what it exposes by default.
func Routes(labels map[string]string) []graph.Route {
	byRouter := make(map[string]*graph.Route)
	route := func(router, rule string) *graph.Route {
		if byRouter[router] == nil {
			byRouter[router] = &graph.Route{Router: router, Rule: rule}
		}
		return byRouter[router]
	}
	// Sorted, because labels that differ only in case set the same option.
	for _, label := range slices.Sorted(maps.Keys(labels)) {
		value := labels[label]
		parts := strings.Split(label, ".")
		keys := strings.Split(strings.ToLower(label), ".")
		switch {
		case keys[0] != "traefik":
		case len(keys) == 2 && keys[1] == "enable":
			if enabled, err := strconv.ParseBool(value); err == nil && !enabled {
				return nil
			}
		case len(keys) >= 5 && keys[2] == "routers" && slices.Contains([]string{"http", "tcp", "udp"}, keys[1]):
			defaultRule := "default rule"
			if keys[1] == "udp" {
				defaultRule = "all traffic"
			}
			current := route(keys[1]+"/"+parts[3], defaultRule)
			if len(keys) > 5 {
				continue
			}
			switch keys[4] {
			case "rule":
				current.Rule = value
			case "entrypoints":
				current.EntryPoints = list(value)
				slices.Sort(current.EntryPoints)
			case "middlewares":
				current.Middlewares = list(value)
			}
		case len(keys) == 3 && keys[1] == "frontend" && keys[2] == "rule":
			route("frontend", "").Rule = value
		case len(keys) == 4 && keys[2] == "frontend" && keys[3] == "rule":
			route("frontend/"+parts[1], "").Rule = value
		}
	}
	var routes []graph.Route
	for _, current := range byRouter {
		routes = append(routes, *current)
	}
	slices.SortFunc(routes, func(left, right graph.Route) int { return cmp.Compare(left.Router, right.Router) })
	return routes
}

func list(value string) []string {
	var items []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}
