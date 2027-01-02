package graph

import (
	"cmp"
	"maps"
	"net"
	"path"
	"slices"
	"strings"
)

// Reachability describes only what static configuration directly establishes.
type Reachability string

const (
	ReachabilityHostExposed Reachability = "host-exposed"
	ReachabilityInternal    Reachability = "internal"
	ReachabilityUnknown     Reachability = "unknown"
)

// Revision is the normalized graph for one configuration revision.
type Revision struct {
	Complete bool      `json:"complete"`
	Services []Service `json:"services"`
	// UnreadProxies are services whose proxy configuration could not be read, so
	// that the routes behind them are unknown.
	UnreadProxies []string `json:"unread_proxies,omitempty"`
	// NetworkNames holds the Docker name of every network that declares one.
	NetworkNames map[string]string `json:"network_names,omitempty"`
}

// Service contains the boundary-relevant facts observed for one service.
type Service struct {
	Name       string    `json:"name"`
	Image      string    `json:"image,omitempty"`
	BaseImage  string    `json:"base_image,omitempty"`
	Bindings   []Binding `json:"bindings,omitempty"`
	Networks   []string  `json:"networks,omitempty"`
	Mounts     []Mount   `json:"mounts,omitempty"`
	Privileged bool      `json:"privileged,omitempty"`
	// HostCapabilities are the granted capabilities that reach beyond the container.
	HostCapabilities []string `json:"host_capabilities,omitempty"`
	HostNetwork      bool     `json:"host_network,omitempty"`
	// NetworkOwner is the service whose network this one uses instead of its own.
	NetworkOwner string `json:"network_owner,omitempty"`
	// SharedBindings are the host ports of the owner. They lead to whichever
	// service on the shared network listens on the container port.
	SharedBindings []Binding    `json:"shared_bindings,omitempty"`
	Routes         []Route      `json:"routes,omitempty"`
	EntryPoints    []EntryPoint `json:"entry_points,omitempty"`
	Reachability   Reachability `json:"reachability"`
}

// Binding is one published host-to-container port mapping.
type Binding struct {
	HostIP    string `json:"host_ip"`
	Published string `json:"published"`
	Target    uint32 `json:"target"`
	Protocol  string `json:"protocol"`
}

// Route is one proxy route that leads to the service.
type Route struct {
	// Proxy is the service that serves the route. It is empty for a route that
	// the service declares for itself, which a proxy may or may not serve.
	Proxy       string   `json:"proxy,omitempty"`
	Router      string   `json:"router"`
	Rule        string   `json:"rule"`
	EntryPoints []string `json:"entry_points,omitempty"`
	Middlewares []string `json:"middlewares,omitempty"`
}

// EntryPoint is one listener of a proxy. Port keeps an unresolved variable as written.
type EntryPoint struct {
	Name     string `json:"name"`
	Port     string `json:"port"`
	Protocol string `json:"protocol"`
	TLS      bool   `json:"tls,omitempty"`
	// Loopback means that only the network namespace of the proxy can connect.
	Loopback   bool   `json:"loopback,omitempty"`
	RedirectTo string `json:"redirect_to,omitempty"`
}

// Mount is one service mount. Sensitive is derived for bind mounts.
type Mount struct {
	Type      string `json:"type"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	ReadOnly  bool   `json:"read_only,omitempty"`
	Sensitive bool   `json:"sensitive,omitempty"`
}

// Normalize returns a sorted graph without mutating the input.
func Normalize(revision Revision) Revision {
	result := Revision{
		Complete:      revision.Complete,
		Services:      make([]Service, 0, len(revision.Services)),
		UnreadProxies: sortedUnique(revision.UnreadProxies),
		NetworkNames:  maps.Clone(revision.NetworkNames),
	}
	for _, service := range revision.Services {
		normalized := Service{
			Name:             service.Name,
			Image:            service.Image,
			BaseImage:        service.BaseImage,
			Bindings:         slices.Clone(service.Bindings),
			Networks:         sortedUnique(service.Networks),
			Mounts:           slices.Clone(service.Mounts),
			Privileged:       service.Privileged,
			HostCapabilities: sortedUnique(service.HostCapabilities),
			HostNetwork:      service.HostNetwork,
			NetworkOwner:     service.NetworkOwner,
			Routes:           slices.Clone(service.Routes),
			EntryPoints:      slices.Clone(service.EntryPoints),
		}
		for index := range normalized.Bindings {
			// One IPv6 address has many spellings.
			if address := net.ParseIP(strings.Trim(normalized.Bindings[index].HostIP, "[]")); address != nil {
				normalized.Bindings[index].HostIP = address.String()
			}
			normalized.Bindings[index].Published = publishedPort(normalized.Bindings[index].Published)
			normalized.Bindings[index].Protocol = strings.ToLower(normalized.Bindings[index].Protocol)
			if normalized.Bindings[index].Protocol == "" {
				normalized.Bindings[index].Protocol = "tcp"
			}
		}
		for index := range normalized.Mounts {
			normalized.Mounts[index].Type = strings.ToLower(normalized.Mounts[index].Type)
			normalized.Mounts[index].Sensitive = slices.Contains([]string{"bind", "npipe"}, normalized.Mounts[index].Type) &&
				IsSensitiveHostPath(normalized.Mounts[index].Source)
		}
		slices.SortFunc(normalized.Bindings, compareBinding)
		slices.SortFunc(normalized.Mounts, compareMount)
		normalized.Reachability = reachability(normalized)
		result.Services = append(result.Services, normalized)
	}
	slices.SortFunc(result.Services, func(left, right Service) int {
		return cmp.Compare(left.Name, right.Name)
	})
	shareNetworks(&result)
	return result
}

// publishedPort gives one spelling to equal host ports: a range of one port is
// that port, and port 0 means that Docker picks one, as does leaving it out.
func publishedPort(published string) string {
	if first, last, isRange := strings.Cut(published, "-"); isRange && first == last {
		published = first
	}
	if published == "0" {
		return ""
	}
	return published
}

// shareNetworks gives every service that joins another network the facts of
// its owner. An unknown or joined owner makes the revision incomplete.
func shareNetworks(revision *Revision) {
	owners := make(map[string]Service, len(revision.Services))
	for _, service := range revision.Services {
		if service.NetworkOwner == "" {
			owners[service.Name] = service
		}
	}
	for index := range revision.Services {
		service := &revision.Services[index]
		if service.NetworkOwner == "" {
			continue
		}
		owner, exists := owners[service.NetworkOwner]
		if !exists {
			revision.Complete = false
			continue
		}
		service.Networks = slices.Clone(owner.Networks)
		service.HostNetwork = owner.HostNetwork
		service.SharedBindings = slices.Clone(owner.Bindings)
		service.Reachability = owner.Reachability
	}
}

// IsWildcardHost reports whether a binding observes an unspecified host address.
func IsWildcardHost(host string) bool {
	if host == "" {
		return true
	}
	address := net.ParseIP(strings.Trim(host, "[]"))
	return address != nil && address.IsUnspecified()
}

// IsLoopbackHost reports whether a binding observes an IP loopback address.
func IsLoopbackHost(host string) bool {
	address := net.ParseIP(strings.Trim(host, "[]"))
	return address != nil && address.IsLoopback()
}

// hostCapabilities can give a compromised container control of the host, or
// access to its files, without any other setting. NET_ADMIN and SYS_PTRACE are
// left out, because they stay inside the container's own namespaces.
var hostCapabilities = []string{"DAC_READ_SEARCH", "SYS_ADMIN", "SYS_MODULE"}

// HostCapabilities returns the capabilities from cap_add that reach beyond the
// container. As in Docker, cap_drop only limits cap_add when that adds ALL.
func HostCapabilities(added, dropped []string) []string {
	added, dropped = capabilityNames(added), capabilityNames(dropped)
	all := slices.Contains(added, "ALL")
	result := make([]string, 0)
	for _, name := range hostCapabilities {
		if slices.Contains(added, name) && !all || all && !slices.Contains(dropped, name) {
			result = append(result, name)
		}
	}
	return result
}

func capabilityNames(values []string) []string {
	result := make([]string, len(values))
	for index, value := range values {
		result[index] = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(value)), "CAP_")
	}
	return result
}

// Windows host paths with the same weight as the Docker socket and the root directory.
const (
	WindowsDockerPipe  = "//./pipe/docker_engine"
	WindowsSystemDrive = "c:/"
)

// WindowsHostPath returns a drive path or named pipe in lower case with forward
// slashes. It works on every platform, so that reports do not depend on it.
func WindowsHostPath(source string) (string, bool) {
	slashed := strings.ToLower(strings.ReplaceAll(source, `\`, "/"))
	// Linux resolves dot segments, so that //./pipe/../etc is /etc there.
	if name, ok := strings.CutPrefix(slashed, "//./pipe/"); ok && path.Clean(slashed) == "/pipe/"+name {
		return "//./pipe/" + name, true
	}
	if len(slashed) < 2 || slashed[0] < 'a' || slashed[0] > 'z' || slashed[1] != ':' ||
		len(slashed) > 2 && slashed[2] != '/' {
		return "", false
	}
	return slashed[:2] + path.Clean("/"+slashed[2:]), true
}

// IsDockerSocket reports whether a bind source is the socket of the Docker API.
func IsDockerSocket(source string) bool {
	cleaned := path.Clean(source)
	return cleaned == "/run/docker.sock" || cleaned == "/var/run/docker.sock"
}

// IsSensitiveHostPath reports whether a bind source directly exposes a sensitive host path.
func IsSensitiveHostPath(source string) bool {
	if windows, ok := WindowsHostPath(source); ok {
		return windows == WindowsDockerPipe || windows == WindowsSystemDrive ||
			windows == "c:/windows" || strings.HasPrefix(windows, "c:/windows/")
	}
	if !strings.HasPrefix(source, "/") {
		return false
	}
	cleaned := path.Clean(source)
	if cleaned == "/" || IsDockerSocket(cleaned) {
		return true
	}
	for _, directory := range []string{"/etc", "/proc", "/sys"} {
		if cleaned == directory || strings.HasPrefix(cleaned, directory+"/") {
			return true
		}
	}
	return false
}

func reachability(service Service) Reachability {
	if service.HostNetwork || len(service.Bindings) > 0 {
		return ReachabilityHostExposed
	}
	if len(service.Networks) > 0 {
		return ReachabilityInternal
	}
	return ReachabilityUnknown
}

func sortedUnique(values []string) []string {
	result := slices.Clone(values)
	slices.Sort(result)
	return slices.Compact(result)
}

func compareBinding(left, right Binding) int {
	if value := cmp.Compare(left.HostIP, right.HostIP); value != 0 {
		return value
	}
	if value := cmp.Compare(left.Published, right.Published); value != 0 {
		return value
	}
	if value := cmp.Compare(left.Target, right.Target); value != 0 {
		return value
	}
	return cmp.Compare(left.Protocol, right.Protocol)
}

func compareMount(left, right Mount) int {
	if value := cmp.Compare(left.Type, right.Type); value != 0 {
		return value
	}
	if value := cmp.Compare(left.Source, right.Source); value != 0 {
		return value
	}
	if value := cmp.Compare(left.Target, right.Target); value != 0 {
		return value
	}
	if left.ReadOnly == right.ReadOnly {
		return 0
	}
	if !left.ReadOnly {
		return -1
	}
	return 1
}
