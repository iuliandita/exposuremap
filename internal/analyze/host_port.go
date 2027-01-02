package analyze

import (
	"fmt"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type hostPort struct {
	service string
	label   string
}

// publishedPort keeps every binding that shares one label, since a wildcard
// label can stand for more than one address family.
type publishedPort struct {
	hostPort
	source   string
	bindings []graph.Binding
}

// compareHostExposure lists every host port and host-network change, including
// narrowing and removal, which the warning rules leave out.
func compareHostExposure(base, head graph.Revision) []report.Change {
	const (
		unpublished = "not published"
		isolated    = "isolated from the host network"
		shared      = "shares the host network"
	)
	renamed := pureServiceRenames(base, head)
	basePorts, baseHostNetwork := hostExposureIndex(base, renamed)
	headPorts, headHostNetwork := hostExposureIndex(head, nil)
	changes := make([]report.Change, 0)
	pairs, added, removed := pairPorts(missingPorts(basePorts, headPorts), missingPorts(headPorts, basePorts))
	for _, pair := range pairs {
		changes = append(changes, report.Change{
			Kind: report.ChangeHostPortChanged, Source: pair.after.source,
			Base: pair.before.label, Head: pair.after.label, Note: changedPortNote(pair.before, pair.after),
		})
	}
	for _, port := range added {
		changes = append(changes, report.Change{
			Kind: report.ChangeHostPortAdded, Source: port.source, Base: unpublished, Head: port.label,
		})
	}
	for _, port := range removed {
		changes = append(changes, report.Change{
			Kind: report.ChangeHostPortRemoved, Source: port.source, Base: port.label, Head: unpublished,
		})
	}
	for service := range headHostNetwork {
		if _, exists := baseHostNetwork[service]; !exists {
			changes = append(changes, report.Change{
				Kind: report.ChangeHostNetworkAdded, Source: service, Base: isolated, Head: shared,
			})
		}
	}
	for service, source := range baseHostNetwork {
		if _, exists := headHostNetwork[service]; !exists {
			changes = append(changes, report.Change{
				Kind: report.ChangeHostNetworkRemoved, Source: source, Base: shared, Head: isolated,
			})
		}
	}
	return changes
}

// hostExposureIndex maps rename-aware identities to the service name used in the revision.
func hostExposureIndex(revision graph.Revision, renamed map[string]string) (map[hostPort]publishedPort, map[string]string) {
	ports := make(map[hostPort]publishedPort)
	hostNetwork := make(map[string]string)
	for _, service := range revision.Services {
		name := canonicalServiceName(service.Name, renamed)
		for _, binding := range service.Bindings {
			key := hostPort{service: name, label: bindingLabel(binding)}
			ports[key] = publishedPort{
				hostPort: key, source: service.Name, bindings: append(ports[key].bindings, binding),
			}
		}
		if service.HostNetwork {
			hostNetwork[name] = service.Name
		}
	}
	return ports, hostNetwork
}

func missingPorts(ports, others map[hostPort]publishedPort) []publishedPort {
	var result []publishedPort
	for key, port := range ports {
		if _, exists := others[key]; !exists {
			result = append(result, port)
		}
	}
	return result
}

type portPair struct {
	before publishedPort
	after  publishedPort
}

// pairPorts joins a removed and an added port of one service into one change.
// It tries the closest match first and never guesses between candidates.
func pairPorts(removed, added []publishedPort) (pairs []portPair, unpairedAdded, unpairedRemoved []publishedPort) {
	for _, similarity := range []func(graph.Binding) string{
		func(binding graph.Binding) string {
			if binding.Published == "" {
				// Two ephemeral ports are not the same host port.
				return "ephemeral|" + bindingLabel(binding)
			}
			return binding.HostIP + "|" + binding.Published
		},
		func(binding graph.Binding) string {
			if binding.Published == "" {
				return "ephemeral|" + bindingLabel(binding)
			}
			return hostScope(binding.HostIP) + "|" + binding.Published
		},
		func(binding graph.Binding) string { return portText(binding.Target) + "|" + binding.Published },
		func(binding graph.Binding) string { return portText(binding.Target) + "|" + hostScope(binding.HostIP) },
		func(binding graph.Binding) string { return portText(binding.Target) },
	} {
		group := func(ports []publishedPort) map[string][]publishedPort {
			result := make(map[string][]publishedPort)
			for _, port := range ports {
				binding := port.bindings[0]
				key := strings.Join([]string{port.service, binding.Protocol, similarity(binding)}, "|")
				result[key] = append(result[key], port)
			}
			return result
		}
		before, after := group(removed), group(added)
		removed, added = nil, nil
		for key, ports := range before {
			if len(ports) == 1 && len(after[key]) == 1 {
				pairs = append(pairs, portPair{before: ports[0], after: after[key][0]})
				delete(after, key)
				continue
			}
			removed = append(removed, ports...)
		}
		for _, ports := range after {
			added = append(added, ports...)
		}
	}
	return pairs, added, removed
}

func changedPortNote(before, after publishedPort) string {
	old, current := before.bindings[0], after.bindings[0]
	sameHost := old.HostIP == current.HostIP || graph.IsWildcardHost(old.HostIP) && graph.IsWildcardHost(current.HostIP)
	var notes []string
	switch {
	case old.Target != current.Target:
		notes = append(notes, fmt.Sprintf("The same host port now leads to container port %d instead of %d.", current.Target, old.Target))
	case sameHost:
		notes = append(notes, "The host port changed and the host address did not.")
	case old.Published == current.Published:
		notes = append(notes, "The host address changed.")
	default:
		notes = append(notes, "The host address and the host port changed.")
	}
	switch wasLocal, isLocal := graph.IsLoopbackHost(old.HostIP), graph.IsLoopbackHost(current.HostIP); {
	case isLocal && !wasLocal:
		notes = append(notes, "Other machines can no longer connect at the old address.")
	case wasLocal && !isLocal:
		notes = append(notes, "The old address accepted connections only from the host.")
	}
	return joinNotes(notes, bindingImpact(after.bindings...))
}
