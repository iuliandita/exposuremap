package analyze

import (
	"slices"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

type peerPair struct {
	source string
	target string
}

type peerPath struct {
	source  string
	network string
	target  string
	// shared maps the Docker name of every network of the pair to its key.
	// network is the first key.
	shared map[string]string
}

func comparePeerPaths(base, head graph.Revision) []report.Change {
	renamed := pureServiceRenames(base, head)
	basePaths := peerPathIndex(base, renamed, true)
	headPaths := peerPathIndex(head, nil, true)
	baseShared := peerPathIndex(base, renamed, false)
	headShared := peerPathIndex(head, nil, false)
	changes := make([]report.Change, 0)

	for pair, path := range headPaths {
		if _, exists := basePaths[pair]; exists {
			continue
		}
		change := report.Change{
			Kind:    report.ChangePeerPathAdded,
			Source:  path.source,
			Network: path.network,
			Target:  path.target,
			Base:    "peer path absent",
			Head:    path.source + " -> " + path.network + " -> " + path.target,
		}
		if before, exists := baseShared[pair]; exists {
			change.Kind = report.ChangePeerPathExposed
			change.Base = before.source + " and " + before.target + " shared " + before.network +
				", but " + before.source + " was not host-exposed"
		}
		changes = append(changes, change)
	}
	for pair, path := range basePaths {
		if _, exists := headPaths[pair]; exists {
			continue
		}
		change := report.Change{
			Kind:    report.ChangePeerPathRemoved,
			Source:  path.source,
			Network: path.network,
			Target:  path.target,
			Base:    path.source + " -> " + path.network + " -> " + path.target,
			Head:    "peer path absent",
		}
		if after, exists := headShared[pair]; exists {
			change.Kind = report.ChangePeerPathUnexposed
			verb, network := " now share ", after.network
			var kept []string
			for name, key := range after.shared {
				if _, exists := path.shared[name]; exists {
					kept = append(kept, key)
				}
			}
			if len(kept) > 0 {
				verb, network = " still share ", slices.Min(kept)
			}
			change.Head = after.source + " and " + after.target + verb + network +
				", but " + after.source + " is no longer host-exposed"
		}
		changes = append(changes, change)
	}
	changes = append(changes, internalPaths(headShared, baseShared, headPaths, report.ChangeInternalPathAdded)...)
	changes = append(changes, internalPaths(baseShared, headShared, basePaths, report.ChangeInternalPathRemoved)...)
	return report.SortChanges(changes)
}

// internalPaths lists the pairs that share a network in only one revision when
// neither service is host-exposed there. Exposed pairs have their own changes.
func internalPaths(shared, others, exposed map[peerPair]peerPath, kind report.ChangeKind) []report.Change {
	var changes []report.Change
	for pair, path := range shared {
		reverse := peerPair{source: pair.target, target: pair.source}
		_, kept := others[pair]
		_, sourceExposed := exposed[pair]
		_, targetExposed := exposed[reverse]
		if path.source > path.target || kept || sourceExposed || targetExposed {
			continue
		}
		present := path.source + " <-> " + path.network + " <-> " + path.target
		change := report.Change{
			Kind: kind, Source: path.source, Network: path.network, Target: path.target,
			Base: "no shared network", Head: present,
		}
		if kind == report.ChangeInternalPathRemoved {
			change.Base, change.Head = change.Head, change.Base
		}
		changes = append(changes, change)
	}
	return changes
}

// peerPathIndex returns every ordered pair of services on a shared network, or
// only the pairs whose source is host-exposed.
func peerPathIndex(revision graph.Revision, renamed map[string]string, exposedOnly bool) map[peerPair]peerPath {
	result := make(map[peerPair]peerPath)
	for _, source := range revision.Services {
		if exposedOnly && source.Reachability != graph.ReachabilityHostExposed {
			continue
		}
		for _, target := range revision.Services {
			if source.Name == target.Name {
				continue
			}
			networks := sharedNetworks(source, target)
			if len(networks) == 0 {
				continue
			}
			pair := peerPair{
				source: canonicalServiceName(source.Name, renamed),
				target: canonicalServiceName(target.Name, renamed),
			}
			shared := make(map[string]string, len(networks))
			for _, network := range networks {
				shared[dockerNetwork(revision, network)] = network
			}
			result[pair] = peerPath{source: source.Name, network: networks[0], target: target.Name, shared: shared}
		}
	}
	return result
}

func canonicalServiceName(name string, renamed map[string]string) string {
	if renamedName := renamed[name]; renamedName != "" {
		return renamedName
	}
	return name
}
