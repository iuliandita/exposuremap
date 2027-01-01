package compose

import (
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/caddyfile"
	"github.com/iuliandita/exposuremap/internal/graph"
)

const defaultCaddyfile = "/etc/caddy/Caddyfile"

// applyCaddyRoutes adds the routes from Caddyfiles that the project mounts to
// the services that they lead to. A Caddyfile that cannot be followed exactly
// adds no routes and is recorded, so that the gap shows in the report.
func applyCaddyRoutes(
	ctx context.Context, snapshot *projectSnapshot, workingDir string, project *types.Project, revision *graph.Revision,
) {
	for index := range revision.Services {
		proxy := revision.Services[index]
		service := project.Services[proxy.Name]
		target, caddy := caddyConfigPath(service.Command)
		source := mountedFile(project, service, target)
		if !isCaddyImage(proxy.Image) && !isCaddyImage(proxy.BaseImage) && source == "" {
			continue
		}
		routes, ok := []caddyfile.Route(nil), false
		if caddy && source != "" {
			if relative, safe := snapshotRelative(snapshot, workingDir, source); safe {
				if content, captured := snapshot.captureOptional(ctx, relative); captured {
					routes, ok = caddyfile.Parse(content)
				}
			}
		}
		if !ok {
			revision.UnreadProxies = append(revision.UnreadProxies, proxy.Name)
			continue
		}
		for _, route := range routes {
			for upstream := range revision.Services {
				if answersTo(project.Services[revision.Services[upstream].Name], route.Upstream) {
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

// caddyConfigPath returns the configuration path inside the container. It
// reports false when the command selects another format.
func caddyConfigPath(command []string) (target string, caddy bool) {
	target = defaultCaddyfile
	for index, argument := range command {
		name, value, inline := strings.Cut(argument, "=")
		if !inline && index+1 < len(command) {
			value = command[index+1]
		}
		switch name {
		case "--config", "-c":
			target = path.Clean(value)
		case "--adapter", "-a":
			if value != "caddyfile" {
				return target, false
			}
		}
	}
	return target, !strings.HasSuffix(target, ".json")
}

// mountedFile returns the repository path that provides target, or "".
func mountedFile(project *types.Project, service types.ServiceConfig, target string) string {
	source, longest := "", -1
	for _, mount := range service.Volumes {
		mounted := path.Clean(mount.Target)
		inside, covers := strings.CutPrefix(target, strings.TrimSuffix(mounted, "/")+"/")
		if mounted != target && !covers || len(mounted) <= longest {
			continue
		}
		longest = len(mounted)
		source = ""
		if mount.Type == types.VolumeTypeBind {
			source = mount.Source
			if mounted != target {
				source = path.Join(source, inside)
			}
		}
	}
	for _, config := range service.Configs {
		if path.Clean(config.Target) == target {
			return project.Configs[config.Source].File
		}
	}
	return source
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

// answersTo reports whether another container can use the name for the service.
func answersTo(service types.ServiceConfig, name string) bool {
	if name == service.Name || name == service.ContainerName || name == service.Hostname {
		return name != ""
	}
	for _, network := range service.Networks {
		if network != nil && slices.Contains(network.Aliases, name) {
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
