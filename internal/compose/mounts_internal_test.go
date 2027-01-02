package compose

import (
	"fmt"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
)

// Every service inherits from the two before it, so there are billions of paths
// to the first one.
func TestEffectiveMountsReadsSharedSourcesOnce(t *testing.T) {
	services := types.Services{}
	for index := range 60 {
		name := fmt.Sprintf("s%02d", index)
		service := types.ServiceConfig{Name: name}
		if index < 2 {
			service.Volumes = []types.ServiceVolumeConfig{{Type: "bind", Source: "/etc", Target: "/host"}}
		} else {
			service.VolumesFrom = []string{fmt.Sprintf("s%02d", index-1), fmt.Sprintf("s%02d:ro", index-2)}
		}
		services[name] = service
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		mounts, unsupported := effectiveMounts(&types.Project{Services: services})
		if unsupported != "" || len(mounts["s59"]) != 1 {
			t.Errorf("mounts = %#v, unsupported = %q", mounts["s59"], unsupported)
		}
		if mounts["s00"][0].ReadOnly || !mounts["s03"][0].ReadOnly {
			t.Errorf("read-only: s00 %t, s03 %t, want only s03", mounts["s00"][0].ReadOnly, mounts["s03"][0].ReadOnly)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("inherited mounts are resolved again for every path")
	}
}
