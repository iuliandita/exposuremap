package compose

import (
	"fmt"
	"maps"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
)

// serviceLabels collects container and deploy labels from the uninterpolated
// model. A label with an unresolved variable keeps its text, because the loader
// would replace the variable with an empty string.
func serviceLabels(model map[string]any, serviceName string, lookup template.Mapping) map[string]string {
	services, _ := model["services"].(map[string]any)
	service, _ := services[serviceName].(map[string]any)
	deploy, _ := service["deploy"].(map[string]any)
	labels := labelMap(deploy["labels"], lookup)
	maps.Copy(labels, labelMap(service["labels"], lookup))
	return labels
}

func labelMap(value any, lookup template.Mapping) map[string]string {
	labels := make(map[string]string)
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			key, text, _ := strings.Cut(resolveText(fmt.Sprint(item), lookup), "=")
			labels[key] = text
		}
	case map[string]any:
		for key, item := range value {
			if item == nil {
				item = ""
			}
			labels[key] = resolveText(fmt.Sprint(item), lookup)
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
