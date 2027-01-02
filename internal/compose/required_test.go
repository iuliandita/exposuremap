package compose_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	composeparser "github.com/iuliandita/exposuremap/internal/compose"
)

func TestParseFileAcceptsRequiredVariablesOutsideTheGraph(t *testing.T) {
	const web = "services:\n  web:\n    image: nginx\n    ports: [\"8080:80\"]\n"
	tests := map[string]string{
		"environment list": web + "    environment: [\"SECRET=${SECRET:?set it}\"]\n",
		"environment map":  web + "    environment:\n      SECRET: ${SECRET?set it}\n",
		"nested default":   web + "    environment:\n      SECRET: ${A:-${SECRET:?set it}}\n",
		"command string":   web + "    command: serve --password ${SECRET:?set it}\n",
		"command list":     web + "    command: [serve, \"${SECRET:?set it}\"]\n",
		"healthcheck":      web + "    healthcheck:\n      test: [CMD, check, \"${SECRET:?set it}\"]\n",
		"extension":        "x-common: &common\n  environment:\n    SECRET: ${SECRET:?set it}\n" + web + "    <<: *common\n",
	}
	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			revision, err := composeparser.ParseFile(context.Background(), writeCompose(t, t.TempDir(), "compose.yaml", contents))
			if err != nil {
				t.Fatalf("error = %v, want a complete revision", err)
			}
			if service := serviceNamed(t, revision, "web"); len(service.Bindings) != 1 || service.Image != "nginx" {
				t.Fatalf("web = %#v", service)
			}
		})
	}
}

func TestParseFileNamesTheFieldOfAMissingRequiredVariable(t *testing.T) {
	tests := map[string]struct{ contents, field string }{
		"env file":        {"services:\n  web:\n    image: nginx\n    env_file: ${FILE:?private message}\n", "services.web.env_file"},
		"profiles":        {"services:\n  web:\n    image: nginx\n    profiles: [\"${PROFILE:?private message}\"]\n", "services.web.profiles"},
		"container name":  {"services:\n  web:\n    image: nginx\n    container_name: ${NAME:?private message}\n", "services.web.container_name"},
		"internal":        {"services:\n  web:\n    image: nginx\nnetworks:\n  app:\n    internal: ${INTERNAL:?private message}\n", "networks.app.internal"},
		"build arguments": {"services:\n  web:\n    build:\n      context: .\n      args:\n        TAG: ${TAG:?private message}\n", "services.web.build"},
		"proxy command":   {"services:\n  web:\n    image: traefik:v3\n    command: --entrypoints.web.address=:${PORT:?private message}\n", "services.web.command"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := composeparser.ParseFile(context.Background(), writeCompose(t, t.TempDir(), "compose.yaml", test.contents))
			var incomplete *composeparser.IncompleteError
			if !errors.As(err, &incomplete) || !strings.HasSuffix(incomplete.Error(), " in "+test.field) || strings.Contains(incomplete.Error(), "private") {
				t.Fatalf("error = %v, want incomplete in %s", err, test.field)
			}
		})
	}
}

func TestParseFileKeepsRequiredVariablesInRoutesAsWritten(t *testing.T) {
	revision, err := composeparser.ParseFile(context.Background(), writeCompose(t, t.TempDir(), "compose.yaml",
		"services:\n  web:\n    image: nginx\n    labels:\n      traefik.http.routers.web.rule: Host(`${DOMAIN:?set it}`)\n"))
	if err != nil {
		t.Fatal(err)
	}
	routes := serviceNamed(t, revision, "web").Routes
	if len(routes) != 1 || routes[0].Rule != "Host(`${DOMAIN:?set it}`)" {
		t.Fatalf("routes = %#v, want the rule as written", routes)
	}
}
