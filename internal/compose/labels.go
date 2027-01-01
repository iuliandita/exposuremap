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
	resolve := func(text string) string {
		if resolved, ok := substituteResolved(text, lookup); ok {
			return resolved
		}
		return text
	}
	labels := make(map[string]string)
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			key, text, _ := strings.Cut(resolve(fmt.Sprint(item)), "=")
			labels[key] = text
		}
	case map[string]any:
		for key, item := range value {
			if item == nil {
				item = ""
			}
			labels[key] = resolve(fmt.Sprint(item))
		}
	}
	return labels
}
