package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const actionCompose = "services:\n  web:\n    image: app\n    ports: [\"%HOST%:8080:80\"]\n"

func TestActionScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the action is tested on Linux runners")
	}
	compose := func(host string) string { return strings.ReplaceAll(actionCompose, "%HOST%", host) }
	tests := map[string]struct {
		base, head map[string]string
		env        map[string]string
		wantFail   bool
		summary    string
		output     string
	}{
		"finding does not fail": {
			base:    map[string]string{"compose.yaml": compose("127.0.0.1")},
			head:    map[string]string{"compose.yaml": compose("0.0.0.0")},
			summary: "EM-COMPOSE-002", output: "complete=true",
		},
		"new file": {
			head:    map[string]string{"compose.yaml": compose("0.0.0.0")},
			summary: "EM-COMPOSE-001", output: "complete=true",
		},
		"removed file": {
			base:    map[string]string{"compose.yaml": compose("0.0.0.0")},
			summary: "was removed", output: "complete=false",
		},
		"incomplete": {
			base:    map[string]string{"compose.yaml": compose("127.0.0.1")},
			head:    map[string]string{"compose.yaml": "services:\n  web:\n    image: app\n    network_mode: container:vpn\n  vpn:\n    image: vpn\n"},
			summary: "Status: `incomplete`", output: "complete=false",
		},
		"override in a subdirectory": {
			base:    map[string]string{"deploy/compose.yaml": compose("127.0.0.1"), "deploy/prod.yaml": "services: {}\n"},
			head:    map[string]string{"deploy/prod.yaml": "services:\n  web:\n    privileged: true\n"},
			env:     map[string]string{"COMPOSE_FILE_INPUT": "deploy/compose.yaml", "OVERRIDE_FILES_INPUT": "deploy/prod.yaml\n"},
			summary: "EM-COMPOSE-004", output: "complete=true",
		},
		"new override": {
			base:    map[string]string{"compose.yaml": compose("127.0.0.1")},
			head:    map[string]string{"prod.yaml": "services:\n  web:\n    privileged: true\n"},
			env:     map[string]string{"OVERRIDE_FILES_INPUT": "prod.yaml"},
			summary: "EM-COMPOSE-004", output: "complete=true",
		},
		"missing in both":    {wantFail: true},
		"path outside":       {env: map[string]string{"COMPOSE_FILE_INPUT": "../compose.yaml"}, wantFail: true},
		"absolute path":      {env: map[string]string{"COMPOSE_FILE_INPUT": "/etc/passwd"}, wantFail: true},
		"unknown base":       {env: map[string]string{"BASE_REF_INPUT": "missing"}, wantFail: true},
		"option as base ref": {env: map[string]string{"BASE_REF_INPUT": "--all"}, wantFail: true},
	}
	source, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// Fill the build cache once, so that the cases do not all compile the same packages.
	build := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(t.TempDir(), "exposuremap"), ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repository, temporary := t.TempDir(), t.TempDir()
			git := func(args ...string) {
				command := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
				command.Dir = repository
				command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
				if output, err := command.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, output)
				}
			}
			write := func(files map[string]string) {
				for path, content := range files {
					path = filepath.Join(repository, path)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			git("init", "-q")
			write(test.base)
			git("add", "-A")
			git("commit", "-q", "--allow-empty", "-m", "base")
			if test.head == nil && test.base != nil {
				git("rm", "-q", "compose.yaml")
			}
			write(test.head)
			git("add", "-A")
			git("commit", "-q", "--allow-empty", "-m", "head")

			summary, output := filepath.Join(temporary, "summary"), filepath.Join(temporary, "output")
			command := exec.Command("bash", filepath.Join(source, "action", "run.sh"))
			command.Env = append(os.Environ(),
				"GITHUB_WORKSPACE="+repository, "GITHUB_ACTION_PATH="+source, "RUNNER_TEMP="+temporary,
				"GITHUB_STEP_SUMMARY="+summary, "GITHUB_OUTPUT="+output,
				"COMPOSE_FILE_INPUT=compose.yaml", "OVERRIDE_FILES_INPUT=", "CONTEXT_FILE_INPUT=", "BASE_REF_INPUT=HEAD^1",
			)
			for key, value := range test.env {
				command.Env = append(command.Env, key+"="+value)
			}
			log, err := command.CombinedOutput()
			if (err != nil) != test.wantFail {
				t.Fatalf("error = %v, want failure %t\n%s", err, test.wantFail, log)
			}
			if test.wantFail {
				if !strings.Contains(string(log), "::error::") {
					t.Fatalf("log has no error annotation:\n%s", log)
				}
				return
			}
			for path, want := range map[string]string{summary: test.summary, output: test.output} {
				content, err := os.ReadFile(path)
				if err != nil || !strings.Contains(string(content), want) {
					t.Errorf("%s = %q, %v, want %q", filepath.Base(path), content, err, want)
				}
			}
		})
	}
}
