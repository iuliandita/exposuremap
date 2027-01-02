package compose

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/iuliandita/exposuremap/internal/graph"
)

// ParseOptions contains explicit inputs used while normalizing one revision.
type ParseOptions struct {
	Variables map[string]string
}

// ProjectInput identifies one bounded Compose project revision.
type ProjectInput struct {
	Primary   string
	Root      string
	Overrides []string
	Variables map[string]string
}

// ParseFile safely loads one regular Compose file and normalizes boundary facts.
func ParseFile(ctx context.Context, filePath string) (graph.Revision, error) {
	return ParseProject(ctx, ProjectInput{Primary: filePath})
}

// ParseFileWithOptions safely loads one regular Compose file with explicit variables.
func ParseFileWithOptions(ctx context.Context, filePath string, options ParseOptions) (graph.Revision, error) {
	return ParseProject(ctx, ProjectInput{Primary: filePath, Variables: options.Variables})
}

// ParseProject safely loads an explicit primary file and ordered overrides.
func ParseProject(ctx context.Context, input ProjectInput) (returnRevision graph.Revision, returnError error) {
	variables := make(map[string]string, len(input.Variables))
	for name, value := range input.Variables {
		variables[name] = value
	}
	overrides := append([]string(nil), input.Overrides...)

	primaryPath, err := filepath.Abs(input.Primary)
	if err != nil || input.Primary == "" {
		return graph.Revision{}, incomplete("prepare Compose project: invalid primary file")
	}
	rootPath := input.Root
	if rootPath == "" {
		rootPath = filepath.Dir(primaryPath)
	} else {
		rootPath, err = filepath.Abs(rootPath)
		if err != nil {
			return graph.Revision{}, incomplete("prepare Compose project: invalid project root")
		}
	}
	entryPaths := append([]string{primaryPath}, overrides...)
	relativePaths := make([]string, len(entryPaths))
	for index, entryPath := range entryPaths {
		absolutePath, absoluteError := filepath.Abs(entryPath)
		if absoluteError != nil {
			return graph.Revision{}, incomplete("prepare Compose project: invalid entry path")
		}
		relativePath, relativeError := pathWithinRoot(rootPath, absolutePath)
		if relativeError != nil {
			return graph.Revision{}, incomplete("prepare Compose project: unsafe entry path")
		}
		relativePaths[index] = relativePath
	}

	snapshot, err := newProjectSnapshot(rootPath)
	if err != nil {
		return graph.Revision{}, incomplete("prepare Compose project: invalid project root")
	}
	defer func() {
		if cleanupError := snapshot.Close(); cleanupError != nil {
			returnRevision = graph.Revision{}
			returnError = incomplete("prepare Compose project: cleanup failed")
		}
	}()

	configFiles := make([]types.ConfigFile, 0, len(relativePaths))
	for index, relativePath := range relativePaths {
		content, captureError := snapshot.capture(ctx, relativePath)
		if captureError != nil {
			return graph.Revision{}, incomplete(
				"prepare Compose project: invalid Compose input: %s %s", inputName(index), inputProblem(captureError))
		}
		configFiles = append(configFiles, types.ConfigFile{
			Filename: snapshot.path(relativePath),
			Content:  content,
		})
	}
	lookup := func(name string) (string, bool) {
		value, exists := variables[name]
		return value, exists
	}
	skippedBuilds, err := collectImports(ctx, snapshot, relativePaths[0], relativePaths, lookup)
	var unsupported *IncompleteError
	if errors.As(err, &unsupported) {
		return graph.Revision{}, unsupported
	}
	if err != nil {
		return graph.Revision{}, incomplete("prepare Compose project: invalid Compose import")
	}
	details := types.ConfigDetails{
		WorkingDir:  filepath.Dir(snapshot.path(relativePaths[0])),
		ConfigFiles: configFiles,
		Environment: types.Mapping{},
	}
	revision, project, skippedEntries, parseError := parseProjectDetails(
		ctx, details, uncapturedImports{snapshot}, variables, snapshot.allContent(),
	)
	if parseError != nil {
		return graph.Revision{}, parseError
	}
	for name := range skippedEntries {
		skippedBuilds[name] = true
	}
	if err := applyBuildFacts(ctx, snapshot, details.WorkingDir, skippedBuilds, project, &revision); err != nil {
		return graph.Revision{}, err
	}
	applyCaddyRoutes(ctx, snapshot, details.WorkingDir, project, &revision)
	return graph.Normalize(revision), nil
}

// inputName names a file by its place among the arguments, because its path can
// be private.
func inputName(index int) string {
	if index == 0 {
		return "the Compose file"
	}
	return fmt.Sprintf("override %d", index)
}

func inputProblem(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "does not exist"
	case errors.Is(err, fs.ErrPermission):
		return "cannot be read, check its permissions"
	case errors.Is(err, errFileLimit):
		return "exceeds the limits of 64 files, 1 MiB per file, and 8 MiB in total"
	}
	return "is not a regular file that can be read"
}

func pathWithinRoot(rootPath, candidatePath string) (string, error) {
	relativePath, err := filepath.Rel(rootPath, candidatePath)
	if err != nil || relativePath == "." || filepath.IsAbs(relativePath) ||
		relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("path is outside root")
	}
	return filepath.Clean(relativePath), nil
}
