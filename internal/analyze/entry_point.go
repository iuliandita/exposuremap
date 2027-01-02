package analyze

import (
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type configuredEntryPoint struct {
	source graph.Service
	entry  graph.EntryPoint
}

// compareEntryPoints lists changes to the listeners of proxies in the project.
func compareEntryPoints(base, head graph.Revision) []report.Change {
	baseEntries := entryPointIndex(base, pureServiceRenames(base, head))
	headEntries := entryPointIndex(head, nil)
	changes := make([]report.Change, 0)
	for key, after := range headEntries {
		before, exists := baseEntries[key]
		if exists && before.entry == after.entry {
			continue
		}
		change := report.Change{
			Kind: report.ChangeProxyEntryPointAdded, Source: after.source.Name,
			Base: "entrypoint " + key.router + " not configured by flags", Head: entryPointLabel(after.entry),
			Note: publishedEntryPoint(after) + ".",
		}
		if exists {
			change.Kind = report.ChangeProxyEntryPointChanged
			change.Base = entryPointLabel(before.entry)
		}
		changes = append(changes, change)
	}
	for key, before := range baseEntries {
		if _, exists := headEntries[key]; exists {
			continue
		}
		note := "Routers that name this entrypoint no longer have it."
		if before.entry.TLS {
			note += " It served TLS."
		}
		if before.entry.RedirectTo != "" {
			note += " It redirected requests to `" + plainCode(before.entry.RedirectTo) + "`."
		}
		changes = append(changes, report.Change{
			Kind: report.ChangeProxyEntryPointRemoved, Source: before.source.Name,
			Base: entryPointLabel(before.entry), Head: "entrypoint " + key.router + " not configured by flags",
			Note: note + " Traefik may still use built-in defaults or a configuration file.",
		})
	}
	return changes
}

func entryPointIndex(revision graph.Revision, renamed map[string]string) map[routeKey]configuredEntryPoint {
	result := make(map[routeKey]configuredEntryPoint)
	for _, service := range revision.Services {
		for _, entry := range service.EntryPoints {
			key := routeKey{service: canonicalServiceName(service.Name, renamed), router: entry.Name}
			result[key] = configuredEntryPoint{source: service, entry: entry}
		}
	}
	return result
}

func entryPointLabel(entry graph.EntryPoint) string {
	label := "entrypoint " + entry.Name + " on port " + entry.Port + "/" + entry.Protocol
	if entry.Loopback {
		label += "; loopback only"
	}
	if entry.TLS {
		label += "; TLS"
	}
	if entry.RedirectTo != "" {
		label += "; redirects to " + entry.RedirectTo
	}
	return label
}

// publishedEntryPoint says where a proxy listener can be reached.
func publishedEntryPoint(configured configuredEntryPoint) string {
	subject := "Entrypoint `" + plainCode(configured.entry.Name) + "` of `" + configured.source.Name + "`"
	if configured.entry.Loopback {
		if configured.source.HostNetwork {
			return subject + " listens only on the loopback address of the host"
		}
		return subject + " listens only on the loopback address inside its container, which a published port does not reach"
	}
	if configured.source.HostNetwork {
		return subject + " listens directly on the host"
	}
	var published []string
	for _, binding := range entryBindings(configured.source) {
		if binding.Protocol == configured.entry.Protocol && portText(binding.Target) == configured.entry.Port {
			published = append(published, "`"+plainCode(bindingLabel(binding))+"`")
		}
	}
	if len(published) == 0 {
		if strings.Contains(configured.entry.Port, "$") {
			return subject + " has a port that depends on a variable without a value"
		}
		return subject + " has no published host port"
	}
	return subject + " is published on the host as " + strings.Join(published, ", ")
}

// routeEntryPointNotes connects a router to the host ports of the proxies that
// share a network with the service and configure the named entrypoints.
func routeEntryPointNotes(head graph.Revision, service string, route graph.Route) []string {
	target := serviceIndex(head)[service]
	var notes []string
	for _, proxy := range head.Services {
		if !proxy.HostNetwork && len(sharedNetworks(proxy, target)) == 0 {
			continue
		}
		for _, entry := range proxy.EntryPoints {
			for _, name := range route.EntryPoints {
				if name == entry.Name {
					notes = append(notes, publishedEntryPoint(configuredEntryPoint{source: proxy, entry: entry})+".")
				}
			}
		}
	}
	return notes
}
