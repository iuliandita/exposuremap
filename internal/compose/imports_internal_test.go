package compose

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
)

// The snapshot is given no import check here, so only the loader guard can stop the read.
func TestLoaderGuardRefusesUncapturedAbsolutePaths(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte("services:\n  target:\n    image: outside-image\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	for name, contents := range map[string]string{
		"extends": "services:\n  web:\n    extends: {file: " + outside + ", service: target}\n",
		"include": "include: [" + outside + "]\n",
	} {
		t.Run(name, func(t *testing.T) {
			snapshot, err := newProjectSnapshot(t.TempDir())
			if err != nil {
				t.Fatalf("newProjectSnapshot() error = %v", err)
			}
			defer snapshot.Close()
			details := types.ConfigDetails{
				WorkingDir:  snapshot.directory,
				ConfigFiles: []types.ConfigFile{{Filename: snapshot.path("compose.yaml"), Content: []byte(contents)}},
				Environment: types.Mapping{},
			}
			revision, _, _, err := parseProjectDetails(
				context.Background(), details, uncapturedImports{snapshot}, nil, []byte(contents),
			)
			if err == nil {
				t.Fatalf("parseProjectDetails() = %#v, want refused import", revision)
			}
		})
	}
}
