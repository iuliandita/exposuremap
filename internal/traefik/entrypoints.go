package traefik

import (
	"cmp"
	"slices"
	"strings"

	"github.com/iuliandita/exposuremap/internal/graph"
)

// IsProxyImage reports whether the image is Traefik itself, by exact name.
func IsProxyImage(image string) bool {
	name, _, _ := strings.Cut(image, "@")
	name = name[strings.LastIndexByte(name, '/')+1:]
	name, _, _ = strings.Cut(name, ":")
	return name == "traefik"
}

// EntryPoints returns the listeners that command flags configure, sorted by
// name. Listeners from configuration files or the environment are not visible.
func EntryPoints(command []string) []graph.EntryPoint {
	byName := make(map[string]*graph.EntryPoint)
	entry := func(name string) *graph.EntryPoint {
		// Traefik ignores the case and keeps the first spelling.
		key := strings.ToLower(name)
		if byName[key] == nil {
			byName[key] = &graph.EntryPoint{Name: name}
		}
		return byName[key]
	}
	for _, argument := range command {
		if argument == "--" {
			break
		}
		flag, value, _ := strings.Cut(argument, "=")
		keys := strings.Split(strings.ToLower(flag), ".")
		if keys[0] != "--entrypoints" && keys[0] != "-entrypoints" {
			continue
		}
		if len(keys) == 1 {
			readLegacyEntryPoint(value, entry)
			continue
		}
		name := strings.Split(flag, ".")[1]
		switch option := strings.Join(keys[2:], "."); {
		case option == "address":
			setAddress(entry(name), value)
		case option == "http.tls":
			entry(name).TLS = value == "" || strings.EqualFold(value, "true")
		case strings.HasPrefix(option, "http.tls."):
			// Any TLS option, such as a certificate resolver, turns TLS on.
			entry(name).TLS = true
		case option == "http.redirections.entrypoint.to":
			entry(name).RedirectTo = value
		}
	}
	var result []graph.EntryPoint
	for _, current := range byName {
		// Without an address there is no listener to report.
		if current.Port != "" {
			result = append(result, *current)
		}
	}
	slices.SortFunc(result, func(left, right graph.EntryPoint) int { return cmp.Compare(left.Name, right.Name) })
	return result
}

// readLegacyEntryPoint reads the version 1 form "Name:https Address::443 TLS".
func readLegacyEntryPoint(value string, entry func(string) *graph.EntryPoint) {
	options := make(map[string]string)
	for _, field := range strings.Fields(value) {
		key, text, _ := strings.Cut(field, ":")
		options[strings.ToLower(key)] = text
	}
	if options["name"] == "" {
		return
	}
	current := entry(options["name"])
	setAddress(current, options["address"])
	_, current.TLS = options["tls"]
	current.RedirectTo = options["redirect.entrypoint"]
}

func setAddress(entry *graph.EntryPoint, address string) {
	address, protocol, found := strings.Cut(address, "/")
	entry.Protocol = "tcp"
	if found {
		entry.Protocol = strings.ToLower(protocol)
	}
	if separator := strings.LastIndexByte(address, ':'); separator >= 0 {
		host := address[:separator]
		entry.Loopback = host == "localhost" || graph.IsLoopbackHost(host)
	}
	// An unresolved "${PORT:-80}" contains a colon of its own.
	if variable := strings.Index(address, "${"); variable >= 0 {
		entry.Port = address[variable:]
		return
	}
	entry.Port = address[strings.LastIndexByte(address, ':')+1:]
}
