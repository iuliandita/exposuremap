package compose

import (
	"maps"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
)

// loaderTexts says how the loader has to fill in the texts that hold a variable
// without a value. In all others it puts an empty string there.
type loaderTexts struct {
	// ports are the published ports. They get a number that stands for the variable.
	ports map[string]struct{}
	// kept are labels and commands. They keep the variable as written.
	kept map[string]struct{}
	// expressions maps those numbers to the variable, and numbers the other way.
	expressions map[string]string
	numbers     map[string]string
}

func newLoaderTexts(model map[string]any, symbolicPorts map[string]string, lookup template.Mapping) loaderTexts {
	texts := loaderTexts{
		ports: make(map[string]struct{}), kept: make(map[string]struct{}),
		expressions: symbolicPorts, numbers: make(map[string]string, len(symbolicPorts)),
	}
	for number, expression := range symbolicPorts {
		variable, _ := symbolicVariable(expression)
		texts.numbers[variable] = number
	}
	keep := func(value any) {
		if text, ok := value.(string); ok && unresolvedInterpolation(text, lookup) {
			texts.kept[text] = struct{}{}
		}
	}
	keepLabels := func(declared any) {
		switch declared := declared.(type) {
		case []any:
			for _, item := range declared {
				keep(item)
				// The loader of the model turns a map into a list when it merges files.
				text, _ := item.(string)
				if key, value, _ := strings.Cut(text, "="); isProxyLabel(key) {
					keep(value)
				}
			}
		case map[string]any:
			for key, value := range declared {
				if isProxyLabel(key) {
					keep(value)
				}
			}
		}
	}
	services, _ := model["services"].(map[string]any)
	for _, service := range services {
		fields, _ := service.(map[string]any)
		ports, _ := fields["ports"].([]any)
		for _, port := range ports {
			if long, ok := port.(map[string]any); ok {
				port = long["published"]
			}
			if text, ok := port.(string); ok && unresolvedInterpolation(text, lookup) {
				texts.ports[text] = struct{}{}
			}
		}
		keepLabels(fields["labels"])
		deploy, _ := fields["deploy"].(map[string]any)
		keepLabels(deploy["labels"])
		if arguments, isList := fields["command"].([]any); isList {
			for _, argument := range arguments {
				keep(argument)
			}
		}
		keep(fields["command"])
	}
	return texts
}

func isProxyLabel(key string) bool { return strings.HasPrefix(strings.ToLower(key), "traefik.") }

func (texts loaderTexts) substitute(text string, lookup template.Mapping) (string, error) {
	if _, isPort := texts.ports[text]; isPort {
		return substituteMissingRequired(text, func(variable string) (string, bool) {
			if value, exists := lookup(variable); exists {
				return value, true
			}
			number, exists := texts.numbers[variable]
			return number, exists
		})
	}
	if _, kept := texts.kept[text]; kept {
		return resolveText(text, lookup), nil
	}
	return substituteMissingRequired(text, lookup)
}

// restore undoes the number in a label or argument that is written like a port.
func (texts loaderTexts) restore(text string) string {
	expression, exists := texts.expressions[text]
	if _, kept := texts.kept[expression]; exists && kept {
		return expression
	}
	return text
}

// labels returns the container and deploy labels.
func (texts loaderTexts) labels(service types.ServiceConfig) map[string]string {
	labels := make(map[string]string)
	if service.Deploy != nil {
		maps.Copy(labels, service.Deploy.Labels)
	}
	maps.Copy(labels, service.Labels)
	for key, value := range labels {
		labels[key] = texts.restore(value)
	}
	return labels
}

func (texts loaderTexts) command(service types.ServiceConfig) []string {
	arguments := make([]string, 0, len(service.Command))
	for _, argument := range service.Command {
		arguments = append(arguments, texts.restore(argument))
	}
	return arguments
}

// resolveText replaces the variables that have a value or a default. The others
// stay as written. So does the whole text when one of them is inside a default.
func resolveText(text string, lookup template.Mapping) string {
	if resolved, ok := substituteResolved(text, lookup); ok {
		return resolved
	}
	if nestedInterpolation(text) {
		return text
	}
	resolved, err := template.SubstituteWithOptions(text, lookup, template.WithReplacementFunction(
		func(variable string, mapping template.Mapping, config *template.Config) (string, error) {
			value, applied, err := template.DefaultReplacementAppliedFunc(variable, mapping, config)
			if err == nil && !applied {
				return variable, nil
			}
			return value, err
		},
	), template.WithoutLogging)
	if err != nil {
		return text
	}
	return resolved
}
