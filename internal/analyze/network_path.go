package analyze

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

var dataServiceImages = map[string]struct{}{
	"postgres":          {},
	"postgresql":        {},
	"mysql":             {},
	"mariadb":           {},
	"mongo":             {},
	"mongodb":           {},
	"redis":             {},
	"valkey":            {},
	"elasticsearch":     {},
	"opensearch":        {},
	"meilisearch":       {},
	"clickhouse":        {},
	"clickhouse-server": {},
	"couchdb":           {},
	"influxdb":          {},
	"neo4j":             {},
	"cockroach":         {},
	"cockroachdb":       {},
	"adminer":           {},
	"phpmyadmin":        {},
	"pgadmin4":          {},
}

// recognizedDataServiceImage returns the image identity that classifies the
// service as a data service, preferring the Compose image over the Dockerfile
// base image, or "" when neither is recognized.
func recognizedDataServiceImage(service graph.Service) string {
	if dataServiceImage(service.Image) {
		return service.Image
	}
	if dataServiceImage(service.BaseImage) {
		return service.BaseImage
	}
	return ""
}

func dataServiceImage(image string) bool {
	withoutDigest, _, _ := strings.Cut(image, "@")
	basename := withoutDigest
	if slash := strings.LastIndexByte(basename, '/'); slash >= 0 {
		basename = basename[slash+1:]
	}
	basename, _, _ = strings.Cut(basename, ":")
	_, recognized := dataServiceImages[strings.ToLower(basename)]
	return recognized
}

func compareDataServicePaths(base, head graph.Revision) []report.Finding {
	findings := make([]report.Finding, 0)
	renamedServices := pureServiceRenames(base, head)
	baseServices := serviceNames(base.Services)
	headServices := serviceIndex(head)
	for _, source := range head.Services {
		if source.Reachability != graph.ReachabilityHostExposed {
			continue
		}
		for _, target := range head.Services {
			if target.Name == source.Name || target.Reachability != graph.ReachabilityInternal {
				continue
			}
			image := recognizedDataServiceImage(target)
			if image == "" {
				continue
			}
			networks := sharedNetworks(source, target)
			if len(networks) == 0 || equivalentBasePath(base, source, target, renamedServices) ||
				ownerGainedPath(base, headServices, source, target, renamedServices) {
				continue
			}
			evidence := source.Name + " -> " + networks[0] + " -> " + target.Name + " (" + image + ")"
			severity := "high"
			if loopbackOnlyEntry(source) || !existedInBase(baseServices, target, renamedServices) {
				severity = "medium"
			}
			findings = append(findings, report.Finding{
				RuleID:     ruleDataService,
				Title:      "Host-exposed service gained a data-service path",
				Severity:   severity,
				Confidence: "medium",
				Service:    source.Name,
				Evidence:   evidence,
				Base:       "data-service path absent",
				Head:       evidence,
				Impact: slices.Concat(
					[]string{"`" + target.Name + "` has no host port. If `" + source.Name + "` is compromised, it can now be used to reach it."},
					entryImpact(source), sharedNetworkImpact(head, source), peerImpact(head, source), hostControlImpact(source),
				),
				Remediation: "Isolate the data service on a network the exposed service does not join, or document why the path is required.",
			})
		}
	}
	return findings
}

// existedInBase separates a path to data that was already there from a data
// service that is added together with the path.
func existedInBase(baseNames map[string]struct{}, service graph.Service, renamedServices map[string]string) bool {
	if _, exists := baseNames[service.Name]; exists {
		return true
	}
	for _, headName := range renamedServices {
		if headName == service.Name {
			return true
		}
	}
	return false
}

// ownerGainedPath reports whether the owner of a shared network has the same
// new path, so that one change does not repeat for every service on it.
func ownerGainedPath(
	base graph.Revision,
	headServices map[string]graph.Service,
	source, target graph.Service,
	renamedServices map[string]string,
) bool {
	owner, joined := headServices[source.NetworkOwner]
	return joined && owner.Name != target.Name && !equivalentBasePath(base, owner, target, renamedServices)
}

func equivalentBasePath(
	base graph.Revision,
	headSource, headTarget graph.Service,
	renamedServices map[string]string,
) bool {
	for _, baseSource := range base.Services {
		if baseSource.Reachability != graph.ReachabilityHostExposed ||
			!sameServiceOrPureRename(baseSource, headSource, renamedServices) {
			continue
		}
		for _, baseTarget := range base.Services {
			if baseTarget.Name == baseSource.Name ||
				!sameServiceOrPureRename(baseTarget, headTarget, renamedServices) {
				continue
			}
			if len(sharedNetworks(baseSource, baseTarget)) > 0 {
				return true
			}
		}
	}
	return false
}

func sameServiceOrPureRename(base, head graph.Service, renamedServices map[string]string) bool {
	if base.Name == head.Name {
		return true
	}
	return renamedServices[base.Name] == head.Name
}

func pureServiceRenames(base, head graph.Revision) map[string]string {
	baseNames := serviceNames(base.Services)
	headNames := serviceNames(head.Services)
	baseServices := boundaryFacts(base)
	headServices := boundaryFacts(head)
	slices.SortFunc(baseServices, compareServiceNames)
	slices.SortFunc(headServices, compareServiceNames)
	unmatchedBase := make([]graph.Service, 0, len(baseServices))
	for _, service := range baseServices {
		if _, unchanged := headNames[service.Name]; !unchanged {
			unmatchedBase = append(unmatchedBase, service)
		}
	}
	unmatchedHead := make([]graph.Service, 0, len(headServices))
	for _, service := range headServices {
		if _, unchanged := baseNames[service.Name]; !unchanged {
			unmatchedHead = append(unmatchedHead, service)
		}
	}

	renamed := make(map[string]string)
	for _, baseService := range unmatchedBase {
		headMatches := matchingBoundaryFacts(baseService, unmatchedHead)
		if len(headMatches) != 1 {
			continue
		}
		baseMatches := matchingBoundaryFacts(headMatches[0], unmatchedBase)
		if len(baseMatches) != 1 {
			continue
		}
		renamed[baseService.Name] = headMatches[0].Name
	}
	return renamed
}

// boundaryFacts returns the services with one spelling for equal host paths and
// for a network that only got another key.
func boundaryFacts(revision graph.Revision) []graph.Service {
	services := slices.Clone(revision.Services)
	for index := range services {
		service := &services[index]
		service.Networks = slices.Clone(service.Networks)
		for position, network := range service.Networks {
			service.Networks[position] = dockerNetwork(revision, network)
		}
		slices.Sort(service.Networks)
		service.Mounts = slices.Clone(service.Mounts)
		for position := range service.Mounts {
			mount := &service.Mounts[position]
			mount.Target = path.Clean(mount.Target)
			if mount.Type != "bind" {
				continue
			}
			if windows, ok := graph.WindowsHostPath(mount.Source); ok {
				mount.Source = windows
			} else {
				mount.Source = path.Clean(mount.Source)
			}
		}
		slices.SortFunc(service.Mounts, func(left, right graph.Mount) int {
			return cmp.Or(cmp.Compare(left.Target, right.Target), cmp.Compare(left.Source, right.Source))
		})
	}
	return services
}

func matchingBoundaryFacts(service graph.Service, candidates []graph.Service) []graph.Service {
	matches := make([]graph.Service, 0)
	for _, candidate := range candidates {
		if sameBoundaryFacts(service, candidate) {
			matches = append(matches, candidate)
		}
	}
	return matches
}

func serviceNames(services []graph.Service) map[string]struct{} {
	names := make(map[string]struct{}, len(services))
	for _, service := range services {
		names[service.Name] = struct{}{}
	}
	return names
}

func compareServiceNames(left, right graph.Service) int {
	return strings.Compare(left.Name, right.Name)
}

func sameBoundaryFacts(base, head graph.Service) bool {
	return base.Image == head.Image &&
		base.BaseImage == head.BaseImage &&
		slices.Equal(base.Bindings, head.Bindings) &&
		slices.Equal(base.Networks, head.Networks) &&
		slices.Equal(base.Mounts, head.Mounts) &&
		base.Privileged == head.Privileged &&
		slices.Equal(base.HostCapabilities, head.HostCapabilities) &&
		base.HostNetwork == head.HostNetwork &&
		base.NetworkOwner == head.NetworkOwner &&
		base.Reachability == head.Reachability
}

// dockerNetwork returns what identifies a network in both revisions. Its key in
// the project can change while the network stays the same.
func dockerNetwork(revision graph.Revision, network string) string {
	if name := revision.NetworkNames[network]; name != "" {
		return name
	}
	return network
}

func sharedNetworks(left, right graph.Service) []string {
	shared := make([]string, 0)
	for _, leftNetwork := range left.Networks {
		if slices.Contains(right.Networks, leftNetwork) {
			shared = append(shared, leftNetwork)
		}
	}
	slices.Sort(shared)
	return slices.Compact(shared)
}
