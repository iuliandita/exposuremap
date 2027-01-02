package analyze

import (
	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

// compareSharedNetworks lists services that start or stop using the network of
// another service.
func compareSharedNetworks(base, head graph.Revision) []report.Change {
	renamed := pureServiceRenames(base, head)
	before := make(map[string]graph.Service, len(base.Services))
	for _, service := range base.Services {
		before[canonicalServiceName(service.Name, renamed)] = service
	}
	after := serviceIndex(head)
	changes := make([]report.Change, 0)
	for name, service := range after {
		old, existed := before[name]
		if canonicalServiceName(old.NetworkOwner, renamed) == service.NetworkOwner {
			continue
		}
		note := "`" + name + "` no longer shares localhost or published ports with `" + old.NetworkOwner + "`."
		if service.HostNetwork && after[canonicalServiceName(old.NetworkOwner, renamed)].HostNetwork {
			note = "`" + name + "` and `" + old.NetworkOwner + "` both use the host network, so they still share localhost."
		}
		if service.NetworkOwner != "" {
			note = joinNotes(sharedNetworkNotes(service), hostControlImpact(service))
		}
		changes = append(changes, report.Change{
			Kind: report.ChangeSharedNetwork, Source: name,
			Base: networkLabel(old, existed), Head: networkLabel(service, true), Note: note,
		})
	}
	for name, old := range before {
		if _, exists := after[name]; !exists && old.NetworkOwner != "" {
			changes = append(changes, report.Change{
				Kind: report.ChangeSharedNetwork, Source: old.Name,
				Base: networkLabel(old, true), Head: networkLabel(old, false),
			})
		}
	}
	return changes
}

func networkLabel(service graph.Service, exists bool) string {
	switch {
	case !exists:
		return "service absent"
	case service.NetworkOwner != "":
		return "the network of " + service.NetworkOwner
	default:
		return "its own network settings"
	}
}

func sharedNetworkNotes(service graph.Service) []string {
	name, owner := "`"+service.Name+"`", "`"+service.NetworkOwner+"`"
	notes := []string{name + " and " + owner + " can connect to each other over localhost, and " + name + " has no network isolation from it."}
	if service.HostNetwork {
		return append(notes, entryImpact(service)...)
	}
	if len(service.SharedBindings) == 0 {
		return append(notes, owner+" publishes no host port.")
	}
	ports := make([]string, 0, len(service.SharedBindings))
	for _, binding := range service.SharedBindings {
		ports = append(ports, "`"+plainCode(bindingLabel(binding))+"`")
	}
	return append(notes, owner+" publishes "+limitedList(ports)+", which leads to whichever of them listens on the container port.")
}

// sharedNetworkImpact names the services that a finding about the owner of a
// network also affects.
func sharedNetworkImpact(head graph.Revision, owner graph.Service) []string {
	var names []string
	for _, service := range head.Services {
		if service.NetworkOwner == owner.Name {
			names = append(names, "`"+service.Name+"`")
		}
	}
	if len(names) == 0 {
		return nil
	}
	verb, pronoun := " uses", "it is"
	if len(names) > 1 {
		verb, pronoun = " use", "they are"
	}
	consequence := "the port may lead there instead."
	if owner.HostNetwork {
		consequence = pronoun + " on the host network too."
	}
	return []string{limitedList(names) + verb + " the same network, so " + consequence}
}
