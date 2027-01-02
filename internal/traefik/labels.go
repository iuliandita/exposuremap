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
		// Traefik ignores the case and keeps the first spelling.
		key := strings.ToLower(router)
		if byRouter[key] == nil {
			byRouter[key] = &graph.Route{Router: router, Rule: rule}
		}
		return byRouter[key]
	}
	enable := ""
	// Sorted, because labels that differ only in case set the same option.
	for _, label := range slices.Sorted(maps.Keys(labels)) {
		value := labels[label]
		parts := strings.Split(label, ".")
		keys := strings.Split(strings.ToLower(label), ".")
		switch {
		case keys[0] != "traefik":
		case len(keys) == 2 && keys[1] == "enable":
			enable = value
		case len(keys) >= 5 && keys[2] == "routers" && slices.Contains([]string{"http", "tcp", "udp"}, keys[1]):
			// Traefik rejects a router name with a dot, so this is no option.
			if len(keys) > 5 && keys[4] != "tls" && keys[4] != "observability" {
				continue
			}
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
	enabled, err := strconv.ParseBool(enable)
	if err == nil && !enabled {
		return nil
	}
	// From version 2 on, Traefik skips a container whose value is no boolean.
	invalid := err != nil && enable != "" && !strings.Contains(enable, "$")
	var routes []graph.Route
	for _, current := range byRouter {
		if invalid && !strings.HasPrefix(current.Router, "frontend") {
			continue
		}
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
