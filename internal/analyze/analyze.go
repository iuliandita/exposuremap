// Package analyze compares normalized revisions using deterministic rules.
package analyze

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

const (
	// RulePackVersion identifies the deterministic Compose boundary rules.
	RulePackVersion = "compose-v12"

	ruleNewHostPort   = "EM-COMPOSE-001"
	ruleBindWidened   = "EM-COMPOSE-002"
	ruleHostNetwork   = "EM-COMPOSE-003"
	ruleSensitiveHost = "EM-COMPOSE-004"
	ruleDataService   = "EM-COMPOSE-005"
)

// Analysis separates informational graph changes from warning findings.
type Analysis struct {
	Changes  []report.Change
	Findings []report.Finding
	// Diagnostics name the inputs that a complete analysis still could not use.
	Diagnostics []string
}

// Compare returns informational changes and warning findings from base to head.
func Compare(base, head graph.Revision) Analysis {
	if !base.Complete || !head.Complete {
		return Analysis{Changes: []report.Change{}, Findings: []report.Finding{}}
	}
	renamed := pureServiceRenames(base, head)
	baseServices := make(map[string]graph.Service, len(base.Services))
	for _, service := range base.Services {
		baseServices[canonicalServiceName(service.Name, renamed)] = service
	}
	headServices := serviceIndex(head)
	baseExposures := hostExposureSet(base)
	headExposures := hostExposureSet(head)
	findings := make([]report.Finding, 0)
	for _, headService := range head.Services {
		baseService := baseServices[headService.Name]
		findings = append(findings, compareBindings(head, baseService, headService, baseExposures, headExposures)...)
		// A joined service follows its owner, whose own finding names it.
		owner := headServices[headService.NetworkOwner]
		ownerChanged := owner.HostNetwork && !baseServices[owner.Name].HostNetwork
		if headService.HostNetwork && !baseService.HostNetwork && !ownerChanged {
			evidence := "network_mode: host added"
			if headService.NetworkOwner != "" {
				evidence = "network_mode: service:" + headService.NetworkOwner + " added, which uses the host network"
			}
			findings = append(findings, report.Finding{
				RuleID:      ruleHostNetwork,
				Title:       "Host network mode introduced",
				Severity:    "high",
				Confidence:  "high",
				Service:     headService.Name,
				Evidence:    evidence,
				Base:        "service did not use the host network namespace",
				Head:        "service uses the host network namespace",
				Impact:      slices.Concat(entryImpact(headService), sharedNetworkImpact(head, headService), hostLoopbackImpact(head, headService), hostControlImpact(headService)),
				Remediation: "Use an isolated Compose network and publish only required ports.",
			})
		}
		if headService.Reachability == graph.ReachabilityHostExposed {
			findings = append(findings, compareSensitiveCapabilities(baseService, headService)...)
		}
	}
	findings = append(findings, compareDataServicePaths(base, head)...)
	return Analysis{
		Changes: report.SortChanges(slices.Concat(
			compareHostExposure(base, head), compareProxyRoutes(base, head),
			compareEntryPoints(base, head), comparePeerPaths(base, head),
			compareSharedNetworks(base, head),
		)),
		Findings:    report.SortFindings(findings),
		Diagnostics: unreadProxyDiagnostics(base, head),
	}
}

func compareBindings(
	revision graph.Revision,
	base, head graph.Service,
	baseExposures, headExposures map[string]struct{},
) []report.Finding {
	baseBySocket := make(map[string][]graph.Binding, len(base.Bindings))
	for _, binding := range base.Bindings {
		key := socketKey(binding)
		baseBySocket[key] = append(baseBySocket[key], binding)
	}
	result := make([]report.Finding, 0)
	emittedWidening := make(map[string]struct{})
	emittedPort := make(map[string]struct{})
	consumedReplacements := make(map[string]struct{})
	for _, binding := range head.Bindings {
		key := socketKey(binding)
		baseBindings := baseBySocket[key]
		if len(baseBindings) == 0 {
			if _, exists := baseExposures[hostExposureKey(head.Name, binding)]; exists {
				continue
			}
			if replacedBinding(head, base.Bindings, binding, headExposures, consumedReplacements) {
				continue
			}
			if _, exists := emittedPort[key]; exists {
				continue
			}
			emittedPort[key] = struct{}{}
			result = append(result, report.Finding{
				RuleID:      ruleNewHostPort,
				Title:       "New host port published",
				Severity:    "medium",
				Confidence:  "high",
				Service:     head.Name,
				Evidence:    bindingLabel(binding),
				Base:        "binding absent",
				Head:        bindingLabel(binding),
				Impact:      slices.Concat(bindingImpact(binding), sharedNetworkImpact(revision, head), peerImpact(revision, head), hostControlImpact(head)),
				Remediation: "Remove the binding or restrict it to the narrowest required host address.",
			})
			continue
		}
		if !graph.IsWildcardHost(binding.HostIP) {
			continue
		}
		if containsWildcard(baseBindings) {
			continue
		}
		for _, baseBinding := range baseBindings {
			if !graph.IsLoopbackHost(baseBinding.HostIP) {
				continue
			}
			if _, exists := emittedWidening[key]; exists {
				break
			}
			emittedWidening[key] = struct{}{}
			result = append(result, report.Finding{
				RuleID:      ruleBindWidened,
				Title:       "Host binding widened from loopback",
				Severity:    "high",
				Confidence:  "high",
				Service:     head.Name,
				Evidence:    bindingLabel(baseBinding) + " -> " + bindingLabel(binding),
				Base:        bindingLabel(baseBinding),
				Head:        bindingLabel(binding),
				Impact:      slices.Concat(bindingImpact(binding), sharedNetworkImpact(revision, head), peerImpact(revision, head), hostControlImpact(head)),
				Remediation: "Restore a loopback host address unless non-local access is intentional.",
			})
			break
		}
	}
	return result
}

func replacedBinding(
	head graph.Service,
	baseBindings []graph.Binding,
	headBinding graph.Binding,
	headExposures map[string]struct{},
	consumed map[string]struct{},
) bool {
	for _, baseBinding := range baseBindings {
		if baseBinding.Target != headBinding.Target || baseBinding.Protocol != headBinding.Protocol ||
			hostScope(baseBinding.HostIP) != hostScope(headBinding.HostIP) {
			continue
		}
		// A binding that became a wildcard in place did not move to another port.
		if slices.ContainsFunc(head.Bindings, func(binding graph.Binding) bool {
			return socketKey(binding) == socketKey(baseBinding) && graph.IsWildcardHost(binding.HostIP)
		}) {
			continue
		}
		key := hostExposureKey(head.Name, baseBinding)
		if _, stillExposed := headExposures[key]; stillExposed {
			continue
		}
		if _, used := consumed[key]; used {
			continue
		}
		consumed[key] = struct{}{}
		return true
	}
	return false
}

func containsWildcard(bindings []graph.Binding) bool {
	for _, binding := range bindings {
		if graph.IsWildcardHost(binding.HostIP) {
			return true
		}
	}
	return false
}

func compareSensitiveCapabilities(base, head graph.Service) []report.Finding {
	result := make([]report.Finding, 0)
	confidence := "high"
	if head.NetworkOwner != "" && !head.HostNetwork {
		confidence = "medium"
	}
	if head.Privileged && !base.Privileged {
		result = append(result, report.Finding{
			RuleID:      ruleSensitiveHost,
			Title:       "Host-exposed service became privileged",
			Severity:    "high",
			Confidence:  confidence,
			Service:     head.Name,
			Evidence:    "privileged: false -> true",
			Base:        "privileged mode disabled",
			Head:        "privileged mode enabled",
			Impact:      slices.Concat(privilegedImpact(), entryImpact(head)),
			Remediation: "Remove privileged mode and grant only the specific capabilities required.",
		})
	}
	// Privileged mode already grants every capability.
	if gained := missingFrom(head.HostCapabilities, base.HostCapabilities); len(gained) > 0 && !base.Privileged && !head.Privileged {
		names := strings.Join(gained, ", ")
		result = append(result, report.Finding{
			RuleID:      ruleSensitiveHost,
			Title:       "Host-exposed service gained a capability that reaches the host",
			Severity:    "high",
			Confidence:  confidence,
			Service:     head.Name,
			Evidence:    "cap_add: " + names,
			Base:        "capability not granted",
			Head:        names + " granted",
			Impact:      slices.Concat(capabilityImpact(gained), entryImpact(head)),
			Remediation: "Remove the capability, or grant a narrower one that covers the need.",
		})
	}
	for _, mount := range head.Mounts {
		if !mount.Sensitive {
			continue
		}
		if slices.ContainsFunc(base.Mounts, func(old graph.Mount) bool { return sameHostAccess(old, mount) }) {
			continue
		}
		severity := "medium"
		if highRiskMount(mount) {
			severity = "high"
		}
		label := fmt.Sprintf("mount %s -> %s", mount.Source, mount.Target)
		result = append(result, report.Finding{
			RuleID:      ruleSensitiveHost,
			Title:       "Host-exposed service gained a sensitive mount",
			Severity:    severity,
			Confidence:  confidence,
			Service:     head.Name,
			Evidence:    label,
			Base:        "mount absent",
			Head:        label,
			Impact:      slices.Concat(mountImpact(mount), entryImpact(head)),
			Remediation: "Remove the host bind or expose the smallest read-only path required.",
		})
	}
	return result
}

// sameHostAccess reports whether the old mount already gave what the new one
// gives. A mount that only becomes writable in place is not a gained mount.
func sameHostAccess(old, mount graph.Mount) bool {
	return mountKey(old) == mountKey(mount) && (!old.ReadOnly || mount.ReadOnly ||
		path.Clean(old.Target) == path.Clean(mount.Target) || graph.IsDockerSocket(mount.Source))
}

func serviceIndex(revision graph.Revision) map[string]graph.Service {
	result := make(map[string]graph.Service, len(revision.Services))
	for _, service := range revision.Services {
		result[service.Name] = service
	}
	return result
}

func hostExposureSet(revision graph.Revision) map[string]struct{} {
	result := make(map[string]struct{})
	for _, service := range revision.Services {
		for _, binding := range service.Bindings {
			result[hostExposureKey(service.Name, binding)] = struct{}{}
		}
	}
	return result
}

// hostExposureKey identifies a host port whichever service publishes it. Docker
// picks an ephemeral port, so that one belongs to its service and container port.
func hostExposureKey(service string, binding graph.Binding) string {
	if binding.Published == "" {
		return fmt.Sprintf("%s|%s|%d|%s", hostScope(binding.HostIP), service, binding.Target, binding.Protocol)
	}
	return fmt.Sprintf("%s|%s|%s", hostScope(binding.HostIP), binding.Published, binding.Protocol)
}

func hostScope(host string) string {
	if graph.IsWildcardHost(host) {
		return "wildcard"
	}
	if graph.IsLoopbackHost(host) {
		return "loopback"
	}
	return "address:" + strings.Trim(host, "[]")
}

func socketKey(binding graph.Binding) string {
	return fmt.Sprintf("%s|%s|%d", binding.Protocol, binding.Published, binding.Target)
}

// mountKey identifies the host path that a mount gives access to. Where it
// appears in the container does not change that access.
func mountKey(mount graph.Mount) string {
	source := path.Clean(mount.Source)
	if windows, ok := graph.WindowsHostPath(mount.Source); ok {
		source = windows
	}
	return mount.Type + "|" + source
}

func portText(port uint32) string {
	return strconv.FormatUint(uint64(port), 10)
}

func bindingLabel(binding graph.Binding) string {
	host := binding.HostIP
	if graph.IsWildcardHost(host) {
		host = "*"
	}
	published := binding.Published
	if published == "" {
		published = "ephemeral"
	}
	return fmt.Sprintf("%s:%s->%d/%s", host, published, binding.Target, binding.Protocol)
}
