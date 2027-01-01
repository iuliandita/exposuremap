package analyze

import (
	"regexp"
	"slices"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
)

// unresolvedVariable skips the dollar sign that ends a regular expression.
var unresolvedVariable = regexp.MustCompile(`\$\{?[A-Za-z_]`)

// addedRouteNote says what a new router means for the service behind it.
func addedRouteNote(head graph.Revision, service string, route graph.Route) string {
	if route.Proxy != "" {
		return addedCaddyRouteNote(head, service, route)
	}
	notes := []string{"If a Traefik proxy picks up this router, matching requests can reach `" + service + "` even without a host port."}
	if len(route.Middlewares) > 0 {
		notes = append(notes, "The router names the middlewares "+codeList(route.Middlewares)+".")
	} else {
		notes = append(notes, noMiddlewareNote(route)...)
	}
	return joinNotes(notes, unresolvedRuleNote(route), routeEntryPointNotes(head, service, route), routedPeerNote(head, service))
}

func removedRouteNote(service string) string {
	return "This router no longer sends requests to `" + service + "`."
}

func changedRouteNote(head graph.Revision, service string, before, after graph.Route) string {
	if after.Proxy != "" {
		return changedCaddyRouteNote(head, service, before, after)
	}
	var notes []string
	if before.Router != after.Router {
		notes = append(notes, "One router replaces another, for example by a rename or a move to newer label syntax. Compare the rules to see whether they match the same requests.")
	} else if before.Rule != after.Rule {
		notes = append(notes, "The router now matches a different set of requests.")
	}
	if !slices.Equal(before.EntryPoints, after.EntryPoints) {
		notes = append(notes, "The router now listens on different proxy entrypoints.")
	}
	if lost := missingFrom(before.Middlewares, after.Middlewares); len(lost) > 0 {
		notes = append(notes, "The router no longer names the middlewares "+codeList(lost)+".")
		if len(after.Middlewares) == 0 {
			notes = append(notes, noMiddlewareNote(after)...)
		}
	}
	if gained := missingFrom(after.Middlewares, before.Middlewares); len(gained) > 0 {
		notes = append(notes, "The router now names the middlewares "+codeList(gained)+".")
	}
	if before.Router == after.Router && len(notes) == 0 {
		notes = append(notes, "The router now names its middlewares in a different order.")
	}
	return joinNotes(notes, unresolvedRuleNote(after), routeEntryPointNotes(head, service, after), routedPeerNote(head, service))
}

// noMiddlewareNote is silent for version 1 labels and UDP, which have no middlewares.
func noMiddlewareNote(route graph.Route) []string {
	if strings.HasPrefix(route.Router, "http/") || strings.HasPrefix(route.Router, "tcp/") {
		return []string{"It names no middleware."}
	}
	return nil
}

func unresolvedRuleNote(route graph.Route) []string {
	if unresolvedVariable.MatchString(route.Rule) {
		return []string{"The rule contains a variable without a value, so the matched hosts are unknown."}
	}
	return nil
}

func routedPeerNote(head graph.Revision, service string) []string {
	return peerImpact(head, serviceIndex(head)[service])
}

// codeList quotes label text so that it cannot act as markup in a report.
func codeList(names []string) string {
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, "`"+plainCode(name)+"`")
	}
	return strings.Join(quoted, ", ")
}

func plainCode(text string) string {
	return strings.ReplaceAll(text, "`", "'")
}

func missingFrom(items, others []string) []string {
	return slices.DeleteFunc(slices.Clone(items), func(item string) bool { return slices.Contains(others, item) })
}

func joinNotes(groups ...[]string) string {
	return strings.Join(slices.Concat(groups...), " ")
}
