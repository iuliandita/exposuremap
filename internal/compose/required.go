package compose

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/iuliandita/exposuremap/internal/traefik"
)

// unusedFields never reach the graph with a blank value. Labels and listed
// command arguments are read from the uninterpolated model, which keeps the
// variable as written.
var unusedFields = []string{"command", "entrypoint", "environment", "healthcheck", "labels"}

// missingRequiredVariable names the first field that requires a variable
// without a value, such as ${NAME:?message}. It leaves out the fields that
// cannot change the graph, where such a variable is usually a secret.
func missingRequiredVariable(model map[string]any, lookup template.Mapping) string {
	for _, section := range slices.Sorted(maps.Keys(model)) {
		entries, isMap := model[section].(map[string]any)
		if strings.HasPrefix(section, "x-") {
			continue
		}
		if !isMap {
			if requiresMissingVariable(model[section], lookup) {
				return section
			}
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			fields, isMap := entries[name].(map[string]any)
			if !isMap {
				if requiresMissingVariable(entries[name], lookup) {
					return section + "." + name
				}
				continue
			}
			for _, field := range slices.Sorted(maps.Keys(fields)) {
				if section == "services" && unusedField(fields, field, lookup) {
					continue
				}
				if requiresMissingVariable(fields[field], lookup) {
					return section + "." + name + "." + field
				}
			}
		}
	}
	return ""
}

func unusedField(service map[string]any, field string, lookup template.Mapping) bool {
	if _, isString := service[field].(string); isString && field == "command" {
		// The entrypoints of a proxy come from the interpolated string.
		image, _ := service["image"].(string)
		return !traefik.IsProxyImage(resolveText(image, lookup))
	}
	return slices.Contains(unusedFields, field) || strings.HasPrefix(field, "x-")
}

func requiresMissingVariable(value any, lookup template.Mapping) bool {
	switch typed := value.(type) {
	case string:
		_, err := template.SubstituteWithOptions(typed, lookup, template.WithoutLogging)
		return isMissingRequired(err)
	case []any:
		return slices.ContainsFunc(typed, func(item any) bool { return requiresMissingVariable(item, lookup) })
	case map[string]any:
		for _, item := range typed {
			if requiresMissingVariable(item, lookup) {
				return true
			}
		}
	}
	return false
}

// substituteMissingRequired lets the loader continue with an empty value.
// missingRequiredVariable has already refused the fields where that matters.
func substituteMissingRequired(value string, mapping template.Mapping) (string, error) {
	result, err := template.Substitute(value, mapping)
	if isMissingRequired(err) {
		return "", nil
	}
	return result, err
}

func isMissingRequired(err error) bool {
	var missing *template.MissingRequiredError
	return errors.As(err, &missing)
}
