package compose

import (
	"path"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/graph"
)

// effectiveMounts returns the mounts of every service, including those it takes
// over with volumes_from. It names a service with a source that is outside the
// project or refers back to the service.
func effectiveMounts(project *types.Project) (mounts map[string][]graph.Mount, unsupported string) {
	mounts = make(map[string][]graph.Mount, len(project.Services))
	for _, name := range project.ServiceNames() {
		if !addMounts(project, name, mounts, nil) {
			return nil, name
		}
	}
	return mounts, ""
}

// addMounts adds the mounts of one service to known. As in Docker, a later
// source replaces an earlier one at the same target, and the mounts of the
// service itself replace both.
func addMounts(project *types.Project, name string, known map[string][]graph.Mount, active []string) bool {
	if _, done := known[name]; done {
		return true
	}
	service, exists := project.Services[name]
	if !exists || slices.Contains(active, name) {
		return false
	}
	active = append(active, name)
	var mounts []graph.Mount
	replace := func(added []graph.Mount) {
		mounts = slices.DeleteFunc(mounts, func(mount graph.Mount) bool {
			return slices.ContainsFunc(added, func(other graph.Mount) bool {
				return path.Clean(other.Target) == path.Clean(mount.Target)
			})
		})
		mounts = append(mounts, added...)
	}
	for _, reference := range service.VolumesFrom {
		source, mode, _ := strings.Cut(reference, ":")
		if !addMounts(project, source, known, active) {
			return false
		}
		inherited := slices.Clone(known[source])
		for index := range inherited {
			inherited[index].ReadOnly = inherited[index].ReadOnly || mode == "ro"
		}
		replace(inherited)
	}
	replace(ownMounts(project, service))
	known[name] = mounts
	return true
}

func ownMounts(project *types.Project, service types.ServiceConfig) []graph.Mount {
	own := make([]graph.Mount, 0, len(service.Volumes))
	for _, volume := range service.Volumes {
		mount := graph.Mount{Type: volume.Type, Source: volume.Source, Target: volume.Target, ReadOnly: volume.ReadOnly}
		if volume.Type == types.VolumeTypeVolume {
			if device, readOnly, bound := boundDevice(project.Volumes[volume.Source]); bound {
				mount.Type, mount.Source, mount.ReadOnly = types.VolumeTypeBind, device, mount.ReadOnly || readOnly
			}
		}
		own = append(own, mount)
	}
	return own
}

// boundDevice returns the host path of a named volume that is a bind mount
// written with driver options.
func boundDevice(volume types.VolumeConfig) (device string, readOnly, bound bool) {
	options := strings.Split(volume.DriverOpts["o"], ",")
	device = volume.DriverOpts["device"]
	if volume.Driver != "" && volume.Driver != "local" || !strings.HasPrefix(device, "/") ||
		!slices.Contains(options, "bind") && !slices.Contains(options, "rbind") {
		return "", false, false
	}
	return device, slices.Contains(options, "ro"), true
}

// unresolvedVolumeDevice names a volume that may be a bind mount of an unknown
// host path.
func unresolvedVolumeDevice(model map[string]any, lookup template.Mapping) string {
	volumes, _ := model["volumes"].(map[string]any)
	names := make([]string, 0, len(volumes))
	for name := range volumes {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		volume, _ := volumes[name].(map[string]any)
		options, _ := volume["driver_opts"].(map[string]any)
		flags, _ := options["o"].(string)
		if containsUnresolvedInterpolation(options["device"], lookup) && strings.Contains(flags, "bind") {
			return "volumes." + name + ".driver_opts"
		}
	}
	return ""
}
