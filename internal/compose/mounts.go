package compose

import (
	"path"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/template"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/graph"
)

// serviceMounts returns the mounts of a service, including those it takes over
// with volumes_from. As in Docker, a later source replaces an earlier one at the
// same target, and the mounts of the service itself replace both. It reports
// false when a source is outside the project or refers back to the service.
func serviceMounts(project *types.Project, service types.ServiceConfig, active ...string) ([]graph.Mount, bool) {
	if slices.Contains(active, service.Name) {
		return nil, false
	}
	active = append(slices.Clone(active), service.Name)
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
		name, mode, _ := strings.Cut(reference, ":")
		source, exists := project.Services[name]
		if !exists {
			return nil, false
		}
		inherited, ok := serviceMounts(project, source, active...)
		if !ok {
			return nil, false
		}
		for index := range inherited {
			inherited[index].ReadOnly = inherited[index].ReadOnly || mode == "ro"
		}
		replace(inherited)
	}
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
	replace(own)
	return mounts, true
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
