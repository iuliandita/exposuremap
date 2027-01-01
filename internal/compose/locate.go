package compose

import (
	"io"
	"os"

	"go.yaml.in/yaml/v4"
)

// ServiceLocation is the line that declares a service.
type ServiceLocation struct {
	Path string
	Line int
}

// LocateServices finds where services are declared. The first path that
// declares a service wins. Files that cannot be read add no locations, because
// a missing line must not change the analysis result.
func LocateServices(paths ...string) map[string]ServiceLocation {
	result := make(map[string]ServiceLocation)
	for _, path := range paths {
		for name, line := range serviceLines(path) {
			if _, exists := result[name]; !exists {
				result[name] = ServiceLocation{Path: path, Line: line}
			}
		}
	}
	return result
}

func serviceLines(path string) map[string]int {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxComposeBytes))
	if err != nil {
		return nil
	}
	var document yaml.Node
	if yaml.Unmarshal(content, &document) != nil || len(document.Content) == 0 {
		return nil
	}
	lines := make(map[string]int)
	eachMapping(document.Content[0], func(key, value *yaml.Node) {
		if key.Value == "services" {
			eachMapping(value, func(name, _ *yaml.Node) { lines[name.Value] = name.Line })
		}
	})
	return lines
}

func eachMapping(node *yaml.Node, visit func(key, value *yaml.Node)) {
	if node.Kind != yaml.MappingNode {
		return
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		visit(node.Content[index], node.Content[index+1])
	}
}
