package compose

import (
	"maps"
	"net"
	"slices"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
)

const (
	// defaultBridge cannot be a Compose network key, because it has a space.
	defaultBridge = "default bridge"
	hostBinding   = "com.docker.network.bridge.host_binding_ipv4"
)

// networkLabels maps every network key to the first key that stands for the same
// Docker network, since several keys can share one name.
func networkLabels(model map[string]any, project *types.Project, lookup template.Mapping) map[string]string {
	declared, _ := model["networks"].(map[string]any)
	labels := make(map[string]string, len(project.Networks))
	first := make(map[string]string, len(project.Networks))
	for _, key := range slices.Sorted(maps.Keys(project.Networks)) {
		identity := project.Networks[key].Name
		fields, _ := declared[key].(map[string]any)
		if name, ok := fields["name"].(string); ok && unresolvedInterpolation(name, lookup) {
			identity = name
		}
		if _, exists := first[identity]; !exists {
			first[identity] = key
		}
		labels[key] = first[identity]
	}
	return labels
}

func serviceNetworks(service types.ServiceConfig, labels map[string]string) []string {
	var networks []string
	for key := range service.Networks {
		label, exists := labels[key]
		if !exists {
			label = key
		}
		networks = append(networks, label)
	}
	if len(networks) == 0 {
		switch service.NetworkMode {
		case "":
			return []string{"default"}
		case "bridge", "default":
			return []string{defaultBridge}
		}
	}
	return networks
}

// defaultHostIP returns the address that Docker uses for a port without one. A
// network can change it. When the networks of a service disagree, the result
// stays empty, which means every address.
func defaultHostIP(project *types.Project, service types.ServiceConfig) string {
	address := ""
	for key := range service.Networks {
		network := project.Networks[key]
		if network.Internal {
			continue
		}
		option := network.DriverOpts[hostBinding]
		if net.ParseIP(option) == nil || address != "" && address != option {
			return ""
		}
		address = option
	}
	return address
}
