// Package action_test runs the script of the GitHub Action on local repositories.
package action_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	closed    = "services:\n  web:\n    image: example/web\n"
	published = closed + "    ports: [\"8080:80\"]\n"
)

type run struct {
	log, summary string
	outputs      map[string]string
	failed       bool
}

func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the action needs a POSIX shell")
	}
	tests := map[string]struct {
		base, head map[string]string
		dirty      map[string]string
		submodule  bool
		inputs     map[string]string
		complete   string
		failed     bool
		log        string
		summary    string
		notSummary string
	}{
		"changed file": {
			base: map[string]string{"compose.yaml": closed}, head: map[string]string{"compose.yaml": published},
			complete: "true", summary: "EM-COMPOSE-001",
		},
		"new file": {
			base: map[string]string{"README": ""}, head: map[string]string{"compose.yaml": published},
			complete: "true", log: "::notice::The Compose file is new", summary: "EM-COMPOSE-001",
		},
		"moved file": {
			base: map[string]string{"compose.yaml": published}, head: map[string]string{"compose.yaml": "", "my stack/compose.yaml": published},
			inputs:   map[string]string{"COMPOSE_FILE_INPUT": "my stack/compose.yaml"},
			complete: "true", log: "::notice::The change moves", notSummary: "EM-COMPOSE-001",
		},
		"moved override": {
			base:     map[string]string{"compose.yaml": closed, "prod.yaml": published},
			head:     map[string]string{"prod.yaml": "", "env/prod.yaml": published},
			inputs:   map[string]string{"OVERRIDE_FILES_INPUT": "env/prod.yaml"},
			complete: "true", notSummary: "EM-COMPOSE-001",
		},
		"moved files in another spelling": {
			base: map[string]string{"compose.yaml": closed, "prod.yaml": published},
			head: map[string]string{"compose.yaml": "", "stack.yaml": closed, "prod.yaml": "", "env/prod.yaml": published},
			inputs: map[string]string{
				"COMPOSE_FILE_INPUT": "./stack.yaml", "OVERRIDE_FILES_INPUT": "env/././/prod.yaml",
			},
			complete: "true", log: "::notice::The change moves", notSummary: "EM-COMPOSE-001",
		},
		"repository as the file": {
			base: map[string]string{"compose.yaml": closed}, head: map[string]string{"compose.yaml": published},
			inputs: map[string]string{"COMPOSE_FILE_INPUT": "./"}, failed: true, log: "names the repository itself",
		},
		"file that is not committed": {
			base: map[string]string{"compose.yaml": closed}, head: map[string]string{"README": "x"},
			dirty:    map[string]string{"local.yaml": published},
			inputs:   map[string]string{"OVERRIDE_FILES_INPUT": "local.yaml"},
			complete: "true", log: "::warning::A file input differs", summary: "EM-COMPOSE-001",
		},
		"deleted override": {
			base:     map[string]string{"compose.yaml": closed, "prod.yaml": published},
			head:     map[string]string{"prod.yaml": ""},
			inputs:   map[string]string{"OVERRIDE_FILES_INPUT": "prod.yaml"},
			complete: "true", log: "::notice::The change deletes an override", summary: "host-port-removed",
		},
		"file that differs from the commit": {
			base: map[string]string{"compose.yaml": closed}, head: map[string]string{"compose.yaml": published},
			dirty:    map[string]string{"compose.yaml": closed},
			complete: "true", log: "::warning::A file input differs",
		},
		"file in a submodule": {
			base: map[string]string{"README": ""}, head: map[string]string{"README": "x"}, submodule: true,
			dirty:    map[string]string{"stack/app/compose.yaml": published},
			inputs:   map[string]string{"COMPOSE_FILE_INPUT": "stack/app/compose.yaml"},
			complete: "false", log: "::warning::The Compose file is in a submodule", summary: "submodule",
		},
		"Windows line endings in the input": {
			base: map[string]string{"compose.yaml": closed, "a.yaml": closed}, head: map[string]string{"a.yaml": published},
			inputs:   map[string]string{"OVERRIDE_FILES_INPUT": "a.yaml \r\n \r\n"},
			complete: "true", summary: "EM-COMPOSE-001",
		},
		"empty file input": {
			base: map[string]string{"compose.yaml": closed}, head: map[string]string{"compose.yaml": published},
			inputs: map[string]string{"COMPOSE_FILE_INPUT": ""}, failed: true, log: "compose-file input is empty",
		},
		"first commit": {
			base: map[string]string{"compose.yaml": closed}, failed: true, log: "first commit of a repository has no base",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			repository := t.TempDir()
			git(t, repository, "init", "--quiet")
			write(t, repository, test.base)
			git(t, repository, "add", "--all")
			if test.submodule {
				git(t, repository, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",stack")
			}
			git(t, repository, "commit", "--quiet", "--message", "base")
			if test.head != nil {
				write(t, repository, test.head)
				if test.submodule {
					git(t, repository, "add", "README")
				} else {
					git(t, repository, "add", "--all")
				}
				git(t, repository, "commit", "--quiet", "--message", "head")
			}
			write(t, repository, test.dirty)

			got := runAction(t, repository, test.inputs)

			if got.failed != test.failed || got.outputs["complete"] != test.complete {
				t.Fatalf("failed = %t, complete = %q, log:\n%s", got.failed, got.outputs["complete"], got.log)
			}
			if !strings.Contains(got.log, test.log) || !strings.Contains(got.summary, test.summary) ||
				test.notSummary != "" && strings.Contains(got.summary, test.notSummary) {
				t.Fatalf("log:\n%s\nsummary:\n%s", got.log, got.summary)
			}
			if test.log == "" && strings.Contains(got.log, "::") {
				t.Fatalf("log = %s, want no annotation", got.log)
			}
			if worktrees := git(t, repository, "worktree", "list"); strings.Count(worktrees, "\n") != 1 {
				t.Fatalf("worktrees left behind: %s", worktrees)
			}
		})
	}
}

func runAction(t *testing.T, repository string, inputs map[string]string) run {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	temporary := t.TempDir()
	output, summary := filepath.Join(temporary, "output"), filepath.Join(temporary, "summary")
	environment := map[string]string{
		"GITHUB_WORKSPACE": repository, "GITHUB_ACTION_PATH": root, "RUNNER_TEMP": temporary,
		"GITHUB_OUTPUT": output, "GITHUB_STEP_SUMMARY": summary,
		"COMPOSE_FILE_INPUT": "compose.yaml", "OVERRIDE_FILES_INPUT": "", "CONTEXT_FILE_INPUT": "", "BASE_REF_INPUT": "HEAD^1",
	}
	for name, value := range inputs {
		environment[name] = value
	}
	script := filepath.Join(root, "action", "run.sh")
	// Opening the script makes go test drop a cached result when it changes.
	if _, err := os.ReadFile(script); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", script)
	command.Env = gitEnvironment()
	for name, value := range environment {
		command.Env = append(command.Env, name+"="+value)
	}
	log, runError := command.CombinedOutput()
	result := run{log: string(log), failed: runError != nil, outputs: make(map[string]string)}
	content, _ := os.ReadFile(summary)
	result.summary = string(content)
	content, _ = os.ReadFile(output)
	for line := range strings.Lines(string(content)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		result.outputs[name] = value
	}
	return result
}

// write creates the files. An empty text removes a file that exists.
func write(t *testing.T, directory string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(directory, name)
		if _, err := os.Stat(path); err == nil && content == "" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func git(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = directory
	command.Env = gitEnvironment()
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", arguments, err, output)
	}
	return string(output)
}

func gitEnvironment() []string {
	return append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com")
}
