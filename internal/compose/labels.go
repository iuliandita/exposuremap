package compose

import (
	"fmt"
	"maps"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
)

// serviceLabels returns the container and deploy labels that the loader merged.
// A label with an unresolved variable comes from the uninterpolated model and
// keeps its text, because the loader replaces the variable with an empty string.
func serviceLabels(model map[string]any, service types.ServiceConfig, lookup template.Mapping) map[string]string {
	services, _ := model["services"].(map[string]any)
	fields, _ := services[service.Name].(map[string]any)
	labels := make(map[string]string)
	if service.Deploy != nil {
		deploy, _ := fields["deploy"].(map[string]any)
		maps.Copy(labels, keepUnresolved(service.Deploy.Labels, deploy["labels"], lookup))
	}
	maps.Copy(labels, keepUnresolved(service.Labels, fields["labels"], lookup))
	return labels
}

func keepUnresolved(loaded types.Labels, declared any, lookup template.Mapping) map[string]string {
	labels := maps.Clone(map[string]string(loaded))
	if labels == nil {
		labels = make(map[string]string)
	}
	switch declared := declared.(type) {
	case []any:
		for _, item := range declared {
			text := fmt.Sprint(item)
			if !unresolvedInterpolation(text, lookup) {
				continue
			}
			key, value, _ := strings.Cut(text, "=")
			if blanked, err := substituteMissingRequired(key, lookup); err == nil {
				delete(labels, blanked)
			}
			labels[key] = value
		}
	case map[string]any:
		for key, item := range declared {
			if text := fmt.Sprint(item); unresolvedInterpolation(text, lookup) {
				labels[key] = text
			}
		}
	}
	return labels
}

// serviceCommand returns the command arguments. List items come from the
// uninterpolated model for the same reason as labels. A command written as one
// string uses the arguments that the loader split.
func serviceCommand(model map[string]any, serviceName string, loaded []string, lookup template.Mapping) []string {
	services, _ := model["services"].(map[string]any)
	service, _ := services[serviceName].(map[string]any)
	items, isList := service["command"].([]any)
	if !isList {
		return loaded
	}
	arguments := make([]string, 0, len(items))
	for _, item := range items {
		arguments = append(arguments, resolveText(fmt.Sprint(item), lookup))
	}
	return arguments
}

func resolveText(text string, lookup template.Mapping) string {
	if resolved, ok := substituteResolved(text, lookup); ok {
		return resolved
	}
	return text
}
