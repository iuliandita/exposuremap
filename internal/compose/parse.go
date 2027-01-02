// Package compose translates one Compose file into the ExposureMap graph.
package compose

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/traefik"
)

var boundaryFields = []string{"image", "ports", "networks", "volumes", "volumes_from", "privileged", "cap_add", "cap_drop", "network_mode"}

// IncompleteError means the input could not be represented safely and completely.
type IncompleteError struct {
	Reason string
}

func (err *IncompleteError) Error() string {
	return err.Reason
}

func parseProjectDetails(
	ctx context.Context,
	details types.ConfigDetails,
	guard loader.ResourceLoader,
	variables map[string]string,
	content []byte,
) (graph.Revision, *types.Project, map[string]bool, error) {
	lookup := func(name string) (string, bool) {
		value, exists := variables[name]
		return value, exists
	}
	options := func(options *loader.Options) {
		options.ResolvePaths = false
		options.SkipResolveEnvironment = true
		options.ResourceLoaders = []loader.ResourceLoader{guard}
		options.SetProjectName("exposuremap", true)
	}
	rawOptions := func(raw *loader.Options) {
		options(raw)
		raw.SkipInterpolation = true
		raw.SkipValidation = true
		raw.SkipConsistencyCheck = true
		raw.SkipDefaultValues = true
		raw.SkipNormalization = true
	}

	model, err := loader.LoadModelWithContext(ctx, details, rawOptions)
	if err != nil {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: invalid or unresolved Compose model")
	}
	if reason := unsupportedConstruct(model); reason != "" {
		return graph.Revision{}, nil, nil, incomplete("unsupported Compose construct: %s", reason)
	}
	skippedBuilds := map[string]bool{}
	flagUnresolvedBuildInterpolation(model, lookup, skippedBuilds)
	symbolicVariables, field := boundaryInterpolation(model, lookup)
	if field != "" {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: unresolved boundary interpolation in %s", field)
	}
	if field := missingRequiredVariable(model, lookup); field != "" {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: required variable has no value in %s", field)
	}
	if field := unresolvedVolumeDevice(model, lookup); field != "" {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: unresolved boundary interpolation in %s", field)
	}
	symbolicPorts, ok := allocateSymbolicPorts(model, content, symbolicVariables, lookup)
	if !ok {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: too many symbolic published ports")
	}
	symbolicValues := make(map[string]string, len(variables)+len(symbolicPorts))
	for name, value := range variables {
		symbolicValues[name] = value
	}
	for sentinel, expression := range symbolicPorts {
		variable, _ := symbolicVariable(expression)
		if _, explicit := symbolicValues[variable]; !explicit {
			symbolicValues[variable] = sentinel
		}
	}
	loaderLookup := func(variable string) (string, bool) {
		value, exists := symbolicValues[variable]
		return value, exists
	}
	normalizedOptions := func(normalized *loader.Options) {
		options(normalized)
		normalized.Interpolate.Substitute = substituteMissingRequired
		normalized.Interpolate.LookupValue = loaderLookup
	}
	normalizedDetails := details
	normalizedDetails.Environment = make(types.Mapping, len(symbolicValues))
	for name, value := range symbolicValues {
		normalizedDetails.Environment[name] = value
	}
	project, err := loader.LoadWithContext(ctx, normalizedDetails, normalizedOptions)
	if err != nil {
		return graph.Revision{}, nil, nil, incomplete("parse compose file: invalid or unresolved Compose model")
	}

	revision := graph.Revision{Complete: true, Services: make([]graph.Service, 0, len(project.Services))}
	networks, names := networkLabels(model, project, lookup)
	revision.NetworkNames = names
	dropUnresolvedContent(model, project, lookup)
	for _, serviceName := range project.ServiceNames() {
		service := project.Services[serviceName]
		mounts, known := serviceMounts(project, service)
		if !known {
			return graph.Revision{}, nil, nil, incomplete(
				"unsupported Compose construct: services.%s.volumes_from", serviceName)
		}
		normalized := graph.Service{
			Name:             serviceName,
			Image:            service.Image,
			Privileged:       service.Privileged,
			HostCapabilities: graph.HostCapabilities(service.CapAdd, service.CapDrop),
			HostNetwork:      service.NetworkMode == "host",
			Routes:           traefik.Routes(serviceLabels(model, service, lookup, loaderLookup)),
			Networks:         serviceNetworks(service, networks),
			Mounts:           mounts,
		}
		if traefik.IsProxyImage(service.Image) {
			normalized.EntryPoints = traefik.EntryPoints(serviceCommand(model, serviceName, service.Command, lookup))
		}
		owner, field := networkOwner(project, service)
		if field != "" {
			return graph.Revision{}, nil, nil, incomplete(
				"unsupported Compose construct: services.%s.%s", serviceName, field)
		}
		normalized.NetworkOwner = owner
		ports := service.Ports
		if !publishesPorts(project, service) {
			ports = nil
		}
		for _, port := range ports {
			published := port.Published
			if expression, exists := symbolicPorts[published]; exists {
				published = expression
			}
			hostIP := port.HostIP
			if hostIP == "" {
				hostIP = defaultHostIP(project, service)
			}
			normalized.Bindings = append(normalized.Bindings, graph.Binding{
				HostIP:    hostIP,
				Published: published,
				Target:    port.Target,
				Protocol:  port.Protocol,
			})
		}
		revision.Services = append(revision.Services, normalized)
	}
	return revision, project, skippedBuilds, nil
}

// networkOwner follows network_mode to the service that owns the network, or
// returns "" when the service has its own. It names the field that makes the
// network unknown: a mode outside the project, a loop, or ports that Docker
// refuses on a joined network.
func networkOwner(project *types.Project, service types.ServiceConfig) (owner, unsupported string) {
	visited := make(map[string]bool)
	for current := service; ; {
		name, joined := strings.CutPrefix(current.NetworkMode, types.ServicePrefix)
		if !joined {
			switch current.NetworkMode {
			case "", "default", "bridge", "host", "none":
			default:
				return "", "network_mode"
			}
			if owner != "" && len(service.Ports) > 0 {
				return "", "ports"
			}
			return owner, ""
		}
		next, exists := project.Services[name]
		if !exists || visited[name] {
			return "", "network_mode"
		}
		visited[name] = true
		owner, current = name, next
	}
}

// publishesPorts reports whether Docker acts on the declared ports. It ignores
// them on the host network, without a network, and when every network is internal.
func publishesPorts(project *types.Project, service types.ServiceConfig) bool {
	if service.NetworkMode == "host" || service.NetworkMode == "none" {
		return false
	}
	for network := range service.Networks {
		if !project.Networks[network].Internal {
			return true
		}
	}
	return len(service.Networks) == 0
}

func unsupportedConstruct(model map[string]any) string {
	// Jobs and pre_start hooks run their own containers, which the graph does not model.
	if _, exists := model["jobs"]; exists {
		return "jobs"
	}
	services, _ := model["services"].(map[string]any)
	serviceNames := make([]string, 0, len(services))
	for serviceName := range services {
		serviceNames = append(serviceNames, serviceName)
	}
	slices.Sort(serviceNames)
	for _, serviceName := range serviceNames {
		service, _ := services[serviceName].(map[string]any)
		for _, field := range []string{"label_file", "pre_start"} {
			if _, exists := service[field]; exists {
				return fmt.Sprintf("services.%s.%s", serviceName, field)
			}
		}
	}
	return ""
}

func boundaryInterpolation(model map[string]any, lookup template.Mapping) (map[string]struct{}, string) {
	symbolicVariables := map[string]struct{}{}
	services, _ := model["services"].(map[string]any)
	serviceNames := make([]string, 0, len(services))
	for serviceName := range services {
		serviceNames = append(serviceNames, serviceName)
	}
	slices.Sort(serviceNames)
	for _, serviceName := range serviceNames {
		service, _ := services[serviceName].(map[string]any)
		for _, field := range boundaryFields {
			value, exists := service[field]
			if !exists {
				continue
			}
			unresolved := false
			if field == "ports" {
				unresolved = collectSymbolicPortVariables(value, symbolicVariables, lookup)
			} else {
				unresolved = containsUnresolvedBoundaryField(field, value, lookup)
			}
			if unresolved {
				return nil, fmt.Sprintf("services.%s.%s", serviceName, field)
			}
		}
	}
	for _, serviceName := range serviceNames {
		service, _ := services[serviceName].(map[string]any)
		for _, field := range boundaryFields {
			value, exists := service[field]
			if !exists {
				continue
			}
			conflict := referencesSymbolicVariables(value, symbolicVariables)
			if field == "ports" {
				conflict = conflictingSymbolicPortVariable(value, symbolicVariables, lookup)
			}
			if conflict {
				return nil, fmt.Sprintf("services.%s.%s", serviceName, field)
			}
		}
		for _, field := range []string{"env_file", "profiles"} {
			if value, exists := service[field]; exists && referencesSymbolicVariables(value, symbolicVariables) {
				return nil, fmt.Sprintf("services.%s.%s", serviceName, field)
			}
		}
	}
	return symbolicVariables, ""
}

func containsUnresolvedBoundaryField(field string, value any, lookup template.Mapping) bool {
	switch field {
	case "networks":
		return containsUnresolvedNetworkName(value, lookup)
	case "volumes":
		return containsUnresolvedSelectedFields(value, []string{"type", "source", "target", "read_only"}, lookup)
	default:
		return containsUnresolvedInterpolation(value, lookup)
	}
}

func collectSymbolicPortVariables(value any, variables map[string]struct{}, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		if !unresolvedInterpolation(typed, lookup) {
			return false
		}
		variable, ok := symbolicShortPortVariable(typed, lookup)
		if !ok {
			return true
		}
		variables[variable] = struct{}{}
	case []any:
		for _, item := range typed {
			if collectSymbolicPortVariables(item, variables, lookup) {
				return true
			}
		}
	case map[string]any:
		for _, field := range []string{"host_ip", "target", "protocol"} {
			if item, exists := typed[field]; exists && containsUnresolvedInterpolation(item, lookup) {
				return true
			}
		}
		published, exists := typed["published"]
		if !exists || !containsUnresolvedInterpolation(published, lookup) {
			return false
		}
		expression, ok := published.(string)
		if !ok {
			return true
		}
		variable, ok := symbolicVariable(expression)
		if !ok {
			return true
		}
		variables[variable] = struct{}{}
	}
	return false
}

func conflictingSymbolicPortVariable(value any, variables map[string]struct{}, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		if variable, ok := symbolicShortPortVariable(typed, lookup); ok {
			typed = strings.Replace(typed, "${"+variable+"}", "65535", 1)
		}
		return referencesSymbolicVariables(typed, variables)
	case []any:
		for _, item := range typed {
			if conflictingSymbolicPortVariable(item, variables, lookup) {
				return true
			}
		}
	case map[string]any:
		for _, field := range []string{"host_ip", "target", "protocol"} {
			if item, exists := typed[field]; exists && referencesSymbolicVariables(item, variables) {
				return true
			}
		}
		published, exists := typed["published"]
		if !exists {
			return false
		}
		if expression, ok := published.(string); ok {
			if variable, symbolic := symbolicVariable(expression); symbolic {
				if _, accepted := variables[variable]; accepted {
					return false
				}
			}
		}
		return referencesSymbolicVariables(published, variables)
	}
	return false
}

func referencesSymbolicVariables(value any, variables map[string]struct{}) bool {
	for name := range template.ExtractVariables(map[string]any{"value": value}, nil) {
		if _, exists := variables[name]; exists {
			return true
		}
	}
	return false
}

func symbolicShortPortVariable(value string, lookup template.Mapping) (string, bool) {
	port := value
	if separator := lastIndexOutsideInterpolation(port, '/'); separator >= 0 {
		protocol, ok := substituteResolved(port[separator+1:], lookup)
		if !ok || protocol == "" {
			return "", false
		}
		port = port[:separator]
	}
	targetSeparator := lastIndexOutsideInterpolation(port, ':')
	if targetSeparator < 0 {
		return "", false
	}
	target, ok := substituteResolved(port[targetSeparator+1:], lookup)
	if !ok || !validPortNumber(target) {
		return "", false
	}
	hostAndPublished := port[:targetSeparator]
	if variable, ok := symbolicVariable(hostAndPublished); ok {
		if _, exists := lookup(variable); exists {
			return "", false
		}
		return variable, true
	}
	publishedSeparator := lastIndexOutsideInterpolation(hostAndPublished, ':')
	if publishedSeparator < 0 {
		return "", false
	}
	host, ok := substituteResolved(hostAndPublished[:publishedSeparator], lookup)
	if !ok || host == "" {
		return "", false
	}
	variable, ok := symbolicVariable(hostAndPublished[publishedSeparator+1:])
	if !ok {
		return "", false
	}
	if _, exists := lookup(variable); exists {
		return "", false
	}
	return variable, true
}

func lastIndexOutsideInterpolation(value string, separator byte) int {
	last := -1
	depth := 0
	for index := 0; index < len(value); index++ {
		if value[index] == '$' && index+1 < len(value) && value[index+1] == '{' {
			depth++
			index++
			continue
		}
		if value[index] == '}' && depth > 0 {
			depth--
			continue
		}
		if value[index] == separator && depth == 0 {
			last = index
		}
	}
	return last
}

func symbolicVariable(expression string) (string, bool) {
	if len(expression) < 4 || !strings.HasPrefix(expression, "${") || expression[len(expression)-1] != '}' {
		return "", false
	}
	name := expression[2 : len(expression)-1]
	for index := range len(name) {
		character := name[index]
		if index == 0 {
			if character != '_' && (character < 'A' || character > 'Z') && (character < 'a' || character > 'z') {
				return "", false
			}
			continue
		}
		if character != '_' && (character < 'A' || character > 'Z') &&
			(character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return "", false
		}
	}
	return name, true
}

func validPortNumber(value string) bool {
	port, err := strconv.Atoi(value)
	return err == nil && port >= 1 && port <= 65535 && strconv.Itoa(port) == value
}

func allocateSymbolicPorts(
	model map[string]any,
	content []byte,
	variables map[string]struct{},
	lookup template.Mapping,
) (map[string]string, bool) {
	used := decimalPorts(content)
	collectConcretePublishedPorts(model, used, lookup)
	names := make([]string, 0, len(variables))
	for name := range variables {
		names = append(names, name)
	}
	slices.Sort(names)
	result := make(map[string]string, len(names))
	candidate := 65535
	for _, name := range names {
		allocated := false
		for candidate > 0 {
			value := strconv.Itoa(candidate)
			candidate--
			if _, exists := used[value]; exists {
				continue
			}
			result[value] = "${" + name + "}"
			allocated = true
			break
		}
		if !allocated {
			return nil, false
		}
	}
	return result, true
}

func decimalPorts(content []byte) map[string]struct{} {
	result := map[string]struct{}{}
	for start := 0; start < len(content); {
		if content[start] < '0' || content[start] > '9' {
			start++
			continue
		}
		end := start + 1
		for end < len(content) && content[end] >= '0' && content[end] <= '9' {
			end++
		}
		if value, err := strconv.Atoi(string(content[start:end])); err == nil && value >= 1 && value <= 65535 {
			result[strconv.Itoa(value)] = struct{}{}
		}
		start = end
	}
	return result
}

func collectConcretePublishedPorts(model map[string]any, used map[string]struct{}, lookup template.Mapping) {
	services, _ := model["services"].(map[string]any)
	for _, service := range services {
		fields, _ := service.(map[string]any)
		ports, _ := fields["ports"].([]any)
		for _, item := range ports {
			switch typed := item.(type) {
			case string:
				if _, symbolic := symbolicShortPortVariable(typed, lookup); symbolic {
					continue
				}
				resolved, err := substitute(typed, lookup)
				if err != nil {
					continue
				}
				configs, err := types.ParsePortConfig(resolved)
				if err != nil {
					continue
				}
				for _, config := range configs {
					if config.Published != "" {
						used[config.Published] = struct{}{}
					}
				}
			case map[string]any:
				published, ok := typed["published"].(string)
				if !ok {
					// A number can be written in another base, such as 0xffff.
					used[fmt.Sprint(typed["published"])] = struct{}{}
					continue
				}
				if variable, symbolic := symbolicVariable(published); symbolic {
					if _, explicit := lookup(variable); !explicit {
						continue
					}
				}
				resolved, err := substitute(published, lookup)
				if err == nil && resolved != "" {
					used[resolved] = struct{}{}
				}
			}
		}
	}
}

func substitute(value string, lookup template.Mapping) (string, error) {
	return template.SubstituteWithOptions(
		value,
		lookup,
		template.WithoutLogging,
	)
}

func containsUnresolvedSelectedFields(value any, fields []string, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		return unresolvedInterpolation(typed, lookup)
	case []any:
		for _, item := range typed {
			if containsUnresolvedSelectedFields(item, fields, lookup) {
				return true
			}
		}
	case map[string]any:
		for _, field := range fields {
			if item, exists := typed[field]; exists && containsUnresolvedInterpolation(item, lookup) {
				return true
			}
		}
	}
	return false
}

func containsUnresolvedNetworkName(value any, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		return unresolvedInterpolation(typed, lookup)
	case []any:
		for _, item := range typed {
			if containsUnresolvedNetworkName(item, lookup) {
				return true
			}
		}
	case map[string]any:
		for network := range typed {
			if unresolvedInterpolation(network, lookup) {
				return true
			}
		}
	}
	return false
}

func containsUnresolvedInterpolation(value any, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		return unresolvedInterpolation(typed, lookup)
	case []any:
		for _, item := range typed {
			if containsUnresolvedInterpolation(item, lookup) {
				return true
			}
		}
	case map[string]any:
		for key, item := range typed {
			if unresolvedInterpolation(key, lookup) || containsUnresolvedInterpolation(item, lookup) {
				return true
			}
		}
	}
	return false
}

func unresolvedInterpolation(value string, lookup template.Mapping) bool {
	_, ok := substituteResolved(value, lookup)
	return !ok
}

func substituteResolved(value string, lookup template.Mapping) (string, bool) {
	if nestedInterpolation(value) {
		// The loader does not report a missing variable inside a default.
		if usesMissingVariable(value, lookup) {
			return "", false
		}
		resolved, err := substitute(value, lookup)
		return resolved, err == nil
	}
	resolved, err := template.SubstituteWithOptions(
		value,
		lookup,
		template.WithReplacementFunction(requireResolvedReplacement),
		template.WithoutLogging,
	)
	return resolved, err == nil
}

func requireResolvedReplacement(
	value string,
	mapping template.Mapping,
	config *template.Config,
) (string, error) {
	replacement, applied, err := template.DefaultReplacementAppliedFunc(value, mapping, config)
	if err != nil {
		return "", err
	}
	if !applied {
		return "", errors.New("unresolved interpolation")
	}
	return replacement, nil
}

func nestedInterpolation(value string) bool {
	for index := 0; index+1 < len(value); index++ {
		if value[index] != '$' {
			continue
		}
		if value[index+1] == '$' {
			index++
			continue
		}
		if value[index+1] != '{' {
			continue
		}
		for nested := index + 2; nested+1 < len(value); nested++ {
			if value[nested] == '}' {
				break
			}
			if value[nested] != '$' {
				continue
			}
			if value[nested+1] == '$' {
				nested++
				continue
			}
			if strings.HasPrefix(value[nested:], "${") {
				return true
			}
		}
	}
	return false
}

// usesMissingVariable follows only the branches that the variables select, so a
// default that is not used may contain anything.
func usesMissingVariable(value string, lookup template.Mapping) bool {
	for index := 0; index+1 < len(value); index++ {
		if value[index] != '$' {
			continue
		}
		index++
		if value[index] == '$' {
			continue
		}
		if value[index] != '{' {
			end := index + variableLength(value[index:])
			if _, exists := lookup(value[index:end]); !exists {
				return true
			}
			index = end - 1
			continue
		}
		end, depth := index+1, 1
		for ; end < len(value) && depth > 0; end++ {
			switch value[end] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		if depth > 0 {
			return true
		}
		body := value[index+1 : end-1]
		index = end - 1
		length := variableLength(body)
		current, exists := lookup(body[:length])
		operator := body[length:]
		word := strings.TrimPrefix(operator, ":")
		if strings.HasPrefix(operator, ":") && current == "" {
			exists = false
		}
		switch {
		case strings.HasPrefix(word, "-"):
			if !exists && usesMissingVariable(word[1:], lookup) {
				return true
			}
		case strings.HasPrefix(word, "+"):
			if exists && usesMissingVariable(word[1:], lookup) {
				return true
			}
		case !exists:
			return true
		}
	}
	return false
}

func variableLength(value string) int {
	for index := range len(value) {
		character := value[index]
		if character != '_' && (character < 'A' || character > 'Z') && (character < 'a' || character > 'z') &&
			(index == 0 || character < '0' || character > '9') {
			return index
		}
	}
	return len(value)
}

func incomplete(format string, arguments ...any) *IncompleteError {
	return &IncompleteError{Reason: fmt.Sprintf(format, arguments...)}
}
