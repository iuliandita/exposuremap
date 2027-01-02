package analyze

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
)

// maxListedServices keeps one impact statement readable in large projects.
const maxListedServices = 5

// The impact statements say what a finding means for an attacker who reaches
// the service. They state only what the head revision establishes, and contain
// no values from the files other than service names.

func bindingImpact(bindings ...graph.Binding) []string {
	var ipv4, ipv6, address, loopback bool
	for _, binding := range bindings {
		switch {
		case binding.HostIP == "":
			ipv4, ipv6 = true, true
		case graph.IsWildcardHost(binding.HostIP):
			if strings.Contains(binding.HostIP, ":") {
				ipv6 = true
			} else {
				ipv4 = true
			}
		case graph.IsLoopbackHost(binding.HostIP):
			loopback = true
		default:
			address = true
		}
	}
	scope := ""
	switch {
	case ipv4 && ipv6:
		scope = "all host interfaces"
	case ipv4:
		scope = "all IPv4 addresses of the host"
	case ipv6:
		scope = "all IPv6 addresses of the host"
	case address:
		scope = "a specific host address"
	case loopback:
		return []string{"Only processes on the host and containers on the host network can connect to its published port."}
	default:
		return nil
	}
	return []string{"The port is bound on " + scope + ". Other machines may be able to connect, depending on routing and firewalls that this file does not show."}
}

func entryImpact(service graph.Service) []string {
	if service.HostNetwork {
		return []string{"Every port its processes open is open on the host itself, with or without a `ports` entry."}
	}
	if service.NetworkOwner != "" {
		owner := "`" + service.NetworkOwner + "`"
		return append([]string{
			"`" + service.Name + "` uses the network of " + owner + ", so a port that " + owner + " publishes leads to it only if it listens on that container port.",
		}, bindingImpact(service.SharedBindings...)...)
	}
	return bindingImpact(service.Bindings...)
}

// entryBindings returns the host ports that can lead to the service.
func entryBindings(service graph.Service) []graph.Binding {
	return slices.Concat(service.Bindings, service.SharedBindings)
}

// loopbackOnlyEntry reports whether the host itself is the only way in.
func loopbackOnlyEntry(service graph.Service) bool {
	bindings := entryBindings(service)
	return !service.HostNetwork && len(bindings) > 0 &&
		!slices.ContainsFunc(bindings, func(binding graph.Binding) bool {
			return !graph.IsLoopbackHost(binding.HostIP)
		})
}

func peerImpact(head graph.Revision, service graph.Service) []string {
	if len(service.Networks) == 0 {
		return nil
	}
	peers := make([]string, 0)
	for _, peer := range head.Services {
		if peer.Name == service.Name || len(sharedNetworks(service, peer)) == 0 {
			continue
		}
		notes := make([]string, 0, 2)
		if recognizedDataServiceImage(peer) != "" {
			notes = append(notes, "data service")
		}
		if peer.Reachability == graph.ReachabilityInternal {
			notes = append(notes, "no host port")
		}
		label := "`" + peer.Name + "`"
		if len(notes) > 0 {
			label += " (" + strings.Join(notes, ", ") + ")"
		}
		peers = append(peers, label)
	}
	switch len(peers) {
	case 0:
		return []string{"No other service in this file shares a network with `" + service.Name + "`."}
	case 1:
		return []string{fmt.Sprintf("If `%s` is compromised, it can connect to 1 service on a shared network: %s.", service.Name, peers[0])}
	default:
		return []string{fmt.Sprintf("If `%s` is compromised, it can connect to %d services on shared networks: %s.",
			service.Name, len(peers), limitedList(peers))}
	}
}

func hostLoopbackImpact(head graph.Revision, service graph.Service) []string {
	names := make([]string, 0)
	for _, other := range head.Services {
		if other.Name != service.Name && other.NetworkOwner == "" && loopbackOnlyEntry(other) {
			names = append(names, "`"+other.Name+"`")
		}
	}
	impact := "It can connect to anything that listens on the host's loopback address"
	if len(names) > 0 {
		impact += ", including the loopback-only ports of " + limitedList(names)
	}
	return []string{impact + "."}
}

func privilegedImpact() []string {
	return []string{"Privileged mode gives the container all capabilities and access to the host's devices. A compromise of this service normally means root on the host."}
}

func capabilityImpact(names []string) []string {
	result := make([]string, 0, len(names))
	for _, name := range names {
		switch name {
		case "DAC_READ_SEARCH":
			result = append(result, "`DAC_READ_SEARCH` skips file read permissions and allows opening files by handle. A process that runs as root in this container may be able to read host files that are not mounted into it.")
		case "SYS_ADMIN":
			result = append(result, "`SYS_ADMIN` allows mounts and many other kernel administration calls. A process that runs as root in this container may be able to take over the host.")
		case "SYS_MODULE":
			result = append(result, "`SYS_MODULE` allows loading kernel modules. A process that runs as root in this container can normally take over the host.")
		}
	}
	return result
}

func mountImpact(mount graph.Mount) []string {
	source := path.Clean(mount.Source)
	windows, onWindows := graph.WindowsHostPath(mount.Source)
	access := "read and change"
	if mount.ReadOnly {
		access = "read"
	}
	switch {
	case strings.HasSuffix(source, "/docker.sock") || windows == graph.WindowsDockerPipe:
		return []string{"Access to the Docker API allows starting a container that mounts the whole host filesystem. A compromise of this service normally means root on the host. A read-only mount does not restrict API requests."}
	case source == "/":
		return []string{"A compromise of this service can " + access + " files across the whole host filesystem, limited only by the user the container runs as."}
	case windows == graph.WindowsSystemDrive:
		return []string{"A compromise of this service can " + access + " files across the whole `C:` drive of the host, limited only by the user the container runs as."}
	case onWindows:
		return []string{"A compromise of this service can " + access + " the mounted host files under `C:\\Windows`, limited only by the user the container runs as."}
	default:
		directory := "/" + strings.SplitN(source, "/", 3)[1]
		return []string{"A compromise of this service can " + access + " the mounted host files under `" + directory + "`, limited only by the user the container runs as."}
	}
}

// hostControlImpact repeats the strongest host access the service has, because
// it decides how much a new way in matters.
func hostControlImpact(service graph.Service) []string {
	if service.Privileged {
		return privilegedImpact()
	}
	for _, mount := range service.Mounts {
		if mount.Sensitive && highRiskMount(mount) {
			return mountImpact(mount)
		}
	}
	return capabilityImpact(service.HostCapabilities)
}

func highRiskMount(mount graph.Mount) bool {
	windows, _ := graph.WindowsHostPath(mount.Source)
	return windows == graph.WindowsDockerPipe || windows == graph.WindowsSystemDrive ||
		path.Clean(mount.Source) == "/" || strings.HasSuffix(path.Clean(mount.Source), "/docker.sock")
}

func limitedList(items []string) string {
	if len(items) <= maxListedServices {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:maxListedServices], ", "), len(items)-maxListedServices)
}
