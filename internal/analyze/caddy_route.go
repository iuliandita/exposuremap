package analyze

import (
	"slices"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
)

// unreadProxies returns the proxies whose routes are unknown in base or head.
// Names from base follow a rename, so that they match the head revision.
func unreadProxies(base, head graph.Revision) map[string]bool {
	renamed := pureServiceRenames(base, head)
	result := make(map[string]bool)
	for _, name := range base.UnreadProxies {
		result[canonicalServiceName(name, renamed)] = true
	}
	for _, name := range head.UnreadProxies {
		result[name] = true
	}
	return result
}

func unreadProxyDiagnostics(base, head graph.Revision) []string {
	var result []string
	for name := range unreadProxies(base, head) {
		result = append(result, "routes of Caddy service "+name+" were not compared: its Caddyfile is missing from the project or uses unsupported syntax")
	}
	slices.Sort(result)
	return result
}

func addedCaddyRouteNote(head graph.Revision, service string, route graph.Route) string {
	notes := []string{"`" + route.Proxy + "` sends matching requests to `" + service + "`, even when `" + service + "` has no host port."}
	if len(route.Middlewares) > 0 {
		notes = append(notes, "These directives can reject a request first: "+codeList(route.Middlewares)+".")
	} else {
		notes = append(notes, unguardedNote)
	}
	return joinNotes(notes, caddyEntryNotes(head, service, route), routedPeerNote(head, service))
}

const unguardedNote = "No recognized directive in the Caddyfile can reject a request before it is proxied."

func changedCaddyRouteNote(head graph.Revision, service string, before, after graph.Route) string {
	var notes []string
	if before.Router != after.Router || before.Proxy != after.Proxy {
		notes = append(notes, "One route replaces another. Compare them to see whether they match the same requests.")
	} else if before.Rule != after.Rule {
		notes = append(notes, "The route now matches a different set of requests.")
	}
	if lost := missingFrom(before.Middlewares, after.Middlewares); len(lost) > 0 {
		notes = append(notes, "No longer applied before the proxy: "+codeList(lost)+".")
		if len(after.Middlewares) == 0 {
			notes = append(notes, unguardedNote)
		}
	}
	if gained := missingFrom(after.Middlewares, before.Middlewares); len(gained) > 0 {
		notes = append(notes, "Now applied before the proxy: "+codeList(gained)+".")
	}
	if len(notes) == 0 {
		notes = append(notes, "The same directives now run in a different order.")
	}
	return joinNotes(notes, caddyEntryNotes(head, service, after), routedPeerNote(head, service))
}

// caddyEntryNotes says where the proxy can be reached and whether it can reach
// the service.
func caddyEntryNotes(head graph.Revision, service string, route graph.Route) []string {
	services := serviceIndex(head)
	proxy, target := services[route.Proxy], services[service]
	name := "`" + route.Proxy + "`"
	var notes []string
	var ports []string
	for _, binding := range entryBindings(proxy) {
		ports = append(ports, "`"+plainCode(bindingLabel(binding))+"`")
	}
	switch {
	case proxy.HostNetwork:
		notes = append(notes, name+" listens directly on the host.")
	case len(ports) > 0:
		notes = append(notes, name+" is published on the host as "+limitedList(ports)+".")
	default:
		notes = append(notes, name+" has no published host port.")
	}
	if len(sharedNetworks(proxy, target)) == 0 && !(proxy.HostNetwork && target.HostNetwork) {
		notes = append(notes, name+" and `"+service+"` share no network in this file, so the route may not work.")
	}
	for _, other := range head.Services {
		if other.NetworkOwner == service {
			notes = append(notes, "`"+other.Name+"` uses the network of `"+service+"`, so the route may lead there instead.")
		}
	}
	return notes
}

func caddyRouteLabel(route graph.Route) string {
	label := route.Router + ": " + route.Rule
	if len(route.Middlewares) > 0 {
		label += "; guards " + strings.Join(route.Middlewares, ", ")
	}
	return label
}
