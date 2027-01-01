package analyze

import (
	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type hostPort struct {
	service string
	label   string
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
	for port := range headPorts {
		if _, exists := basePorts[port]; !exists {
			changes = append(changes, report.Change{
				Kind: report.ChangeHostPortAdded, Source: port.service, Base: unpublished, Head: port.label,
			})
		}
	}
	for port, source := range basePorts {
		if _, exists := headPorts[port]; !exists {
			changes = append(changes, report.Change{
				Kind: report.ChangeHostPortRemoved, Source: source, Base: port.label, Head: unpublished,
			})
		}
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
func hostExposureIndex(revision graph.Revision, renamed map[string]string) (map[hostPort]string, map[string]string) {
	ports := make(map[hostPort]string)
	hostNetwork := make(map[string]string)
	for _, service := range revision.Services {
		name := canonicalServiceName(service.Name, renamed)
		for _, binding := range service.Bindings {
			ports[hostPort{service: name, label: bindingLabel(binding)}] = service.Name
		}
		if service.HostNetwork {
			hostNetwork[name] = service.Name
		}
	}
	return ports, hostNetwork
}
