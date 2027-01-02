package compose

import (
	"cmp"
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/caddyfile"
	"github.com/iuliandita/exposuremap/internal/graph"
)

// The official image starts Caddy with this file and in this directory.
const (
	defaultCaddyfile = "/etc/caddy/Caddyfile"
	caddyWorkingDir  = "/srv"
)

// applyCaddyRoutes adds the routes from Caddyfiles that the project mounts to
// the services that they lead to. A Caddyfile that cannot be followed exactly
// adds no routes and is recorded, so that the gap shows in the report.
func applyCaddyRoutes(
	ctx context.Context, snapshot *projectSnapshot, workingDir string, project *types.Project, revision *graph.Revision,
) {
	for index := range revision.Services {
		proxy := revision.Services[index]
		service := project.Services[proxy.Name]
		official := isCaddyImage(proxy.Image) || isCaddyImage(proxy.BaseImage)
		target, caddy := caddyConfigPath(service, official)
		if !official {
			// Another image counts when it gets a file where Caddy looks for one.
			expected := target
			if !caddy {
				expected = defaultCaddyfile
			}
			// A service that only inherits the file, such as a backup job, does not.
			own := service
			own.VolumesFrom = nil
			if _, _, mounted := mountedConfig(project, own, expected); !mounted {
				continue
			}
		}
		routes, ok := []caddyfile.Route(nil), false
		if caddy {
			source, content, _ := mountedConfig(project, service, target)
			captured := content != nil
			if source != "" {
				if relative, safe := snapshotRelative(snapshot, workingDir, source); safe {
					content, captured = snapshot.captureOptional(ctx, relative)
				}
			}
			if captured {
				routes, ok = caddyfile.Parse(content)
			}
		}
		if !ok {
			revision.UnreadProxies = append(revision.UnreadProxies, proxy.Name)
			continue
		}
		for _, route := range routes {
			for upstream := range revision.Services {
				if answersTo(project, service, project.Services[revision.Services[upstream].Name], route.Upstream) {
					addCaddyRoute(&revision.Services[upstream], proxy.Name, route)
				}
			}
		}
	}
}

// addCaddyRoute keeps routers unique, because a site can hold several proxies
// with the same matcher.
func addCaddyRoute(service *graph.Service, proxy string, route caddyfile.Route) {
	added := graph.Route{
		Proxy: proxy, Router: strings.TrimSpace("caddy/" + route.Site + " " + route.Path), Rule: route.Rule, Middlewares: route.Guards,
	}
	for slices.ContainsFunc(service.Routes, func(existing graph.Route) bool {
		return existing.Proxy == proxy && existing.Router == added.Router
	}) {
		added.Router += "+"
	}
	service.Routes = append(service.Routes, added)
}

// caddyConfigPath returns the path of the Caddyfile inside the container. It
// reports false when the service starts something else, or in a way that does
// not show the path, such as a script. Only the official image is known to start
// Caddy when nothing names it, and to use caddyWorkingDir.
func caddyConfigPath(service types.ServiceConfig, official bool) (target string, known bool) {
	arguments := slices.Concat(service.Entrypoint, service.Command)
	if len(arguments) == 0 {
		return defaultCaddyfile, true
	}
	arguments, known = caddyArguments(arguments)
	if !known && !official || len(arguments) == 0 || arguments[0] != "run" && arguments[0] != "start" {
		return "", false
	}
	// Without the option, Caddy looks in its working directory.
	target = "Caddyfile"
	for index, argument := range arguments {
		name, value, inline := strings.Cut(argument, "=")
		if !inline && index+1 < len(arguments) {
			value = arguments[index+1]
		}
		switch name {
		case "--config", "-c":
			target = value
		case "--adapter", "-a":
			if value != "caddyfile" {
				return "", false
			}
		}
	}
	if !path.IsAbs(target) {
		if service.WorkingDir == "" && !official {
			return "", false
		}
		target = path.Join("/", cmp.Or(service.WorkingDir, caddyWorkingDir), target)
	}
	return path.Clean(target), !strings.HasSuffix(target, ".json")
}

// caddyArguments returns what follows the caddy program, and whether anything
// names it. It reads a shell line only when that holds one plain command.
func caddyArguments(arguments []string) ([]string, bool) {
	for index, argument := range arguments {
		if path.Base(argument) == "caddy" {
			return arguments[index+1:], true
		}
		if strings.Contains(strings.TrimSpace(argument), " ") {
			if strings.ContainsAny(argument, "\n;&|$<>()`\"'\\*?#") {
				return nil, false
			}
			return caddyArguments(strings.Fields(argument))
		}
	}
	return arguments, false
}

// mountedConfig returns what the project puts at target: a repository path, or
// the content itself. Both are empty for a mount that it cannot read.
func mountedConfig(
	project *types.Project, service types.ServiceConfig, target string,
) (source string, content []byte, mounted bool) {
	for _, config := range service.Configs {
		if path.Join("/", cmp.Or(config.Target, config.Source)) != target {
			continue
		}
		declared := project.Configs[config.Source]
		if declared.Content != "" {
			content = []byte(declared.Content)
		}
		return declared.File, content, true
	}
	longest := -1
	mounts, _ := serviceMounts(project, service)
	for _, mount := range mounts {
		at := path.Clean(mount.Target)
		inside, covers := strings.CutPrefix(target, strings.TrimSuffix(at, "/")+"/")
		if at != target && !covers || len(at) <= longest {
			continue
		}
		longest = len(at)
		source = ""
		if mount.Type == types.VolumeTypeBind {
			source = mount.Source
			if at != target {
				source = path.Join(source, inside)
			}
		}
	}
	return source, nil, source != ""
}

// dropUnresolvedContent removes inline configs that use a variable without a
// value, because the loader replaces it with an empty string.
func dropUnresolvedContent(model map[string]any, project *types.Project, lookup template.Mapping) {
	declared, _ := model["configs"].(map[string]any)
	for key, config := range project.Configs {
		fields, _ := declared[key].(map[string]any)
		if content, ok := fields["content"].(string); ok && unresolvedInterpolation(content, lookup) {
			config.Content = ""
			project.Configs[key] = config
		}
	}
}

func snapshotRelative(snapshot *projectSnapshot, workingDir, source string) (string, bool) {
	if strings.Contains(source, "$") {
		return "", false
	}
	if !filepath.IsAbs(source) {
		source = filepath.Join(workingDir, source)
	}
	relative, err := filepath.Rel(snapshot.directory, source)
	if err != nil {
		return "", false
	}
	cleaned, err := cleanRootRelative(relative)
	return cleaned, err == nil
}

// answersTo reports whether the proxy can use the name for the service. An alias
// exists only on its own network. When the two share no network at all, the name
// still counts, because the report then says that the route may not work.
func answersTo(project *types.Project, proxy, service types.ServiceConfig, name string) bool {
	if name == service.Name || name == service.ContainerName || name == service.Hostname {
		return name != ""
	}
	if owner, _ := networkOwner(project, proxy); owner != "" {
		proxy = project.Services[owner]
	}
	shared, aliased := false, false
	for key, network := range service.Networks {
		visible := joins(project, proxy, key)
		if network != nil && slices.Contains(network.Aliases, name) {
			if visible {
				return true
			}
			aliased = true
		}
		shared = shared || visible
	}
	return aliased && !shared
}

// joins reports whether the service is on the network, by key or by name.
func joins(project *types.Project, service types.ServiceConfig, network string) bool {
	for key := range service.Networks {
		if name := project.Networks[key].Name; key == network || name != "" && name == project.Networks[network].Name {
			return true
		}
	}
	return false
}

func isCaddyImage(image string) bool {
	name, _, _ := strings.Cut(image, "@")
	name = name[strings.LastIndexByte(name, '/')+1:]
	name, _, _ = strings.Cut(name, ":")
	return name == "caddy"
}
