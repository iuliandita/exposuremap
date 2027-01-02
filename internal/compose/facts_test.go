package compose_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	composeparser "github.com/iuliandita/exposuremap/internal/compose"
	"github.com/iuliandita/exposuremap/internal/graph"
)

func parseFacts(t *testing.T, contents string) graph.Revision {
	t.Helper()
	revision, err := composeparser.ParseFileWithOptions(
		context.Background(), writeCompose(t, t.TempDir(), "compose.yaml", contents),
		composeparser.ParseOptions{Variables: map[string]string{"SET": "8080"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func TestParseFileReadsEqualSpellingsAlike(t *testing.T) {
	const web = "services:\n  web:\n    image: nginx\n"
	tests := map[string][2]string{
		"nested default": {
			web + "    ports: [\"8080:80\"]\n",
			web + "    ports: [\"${PORT:-${ALT:-8080}}:80\"]\n",
		},
		"nested default with a value inside": {
			web + "    ports: [\"8080:80\"]\n",
			web + "    ports: [\"${PORT:-${SET}}:80\"]\n",
		},
		"unused nested default without a value": {
			web + "    ports: [\"8080:80\"]\n",
			web + "    ports: [\"${SET:-${MISSING}}:80\"]\n",
		},
		"unused nested alternative without a value": {
			web,
			"services:\n  web:\n    image: nginx${MISSING:+:${OTHER}}\n",
		},
		"IPv6 address": {
			web + "    ports: [\"[::1]:8080:80\"]\n",
			web + "    ports: [{host_ip: \"0:0:0:0:0:0:0:1\", published: 8080, target: 80}]\n",
		},
		"volume with bind options": {
			web + "    volumes: [\"/etc:/data:ro\"]\n",
			web + "    volumes: [\"data:/data:ro\"]\nvolumes:\n  data: {driver_opts: {type: none, o: bind, device: /etc}}\n",
		},
		"read-only volume with bind options": {
			web + "    volumes: [\"/etc:/data:ro\"]\n",
			web + "    volumes: [\"data:/data\"]\nvolumes:\n  data: {driver_opts: {type: none, o: \"bind,ro\", device: /etc}}\n",
		},
		"host address from the network": {
			web + "    ports: [\"127.0.0.1:8080:80\", \"0.0.0.0:81:81\"]\n",
			web + "    ports: [\"8080:80\", \"0.0.0.0:81:81\"]\nnetworks:\n  default: {driver_opts: {com.docker.network.bridge.host_binding_ipv4: 127.0.0.1}}\n",
		},
		"any free host port": {
			web + "    ports: [\"80\"]\n",
			web + "    ports: [{target: 80, published: \"0\"}]\n",
		},
		"range of one host port": {
			web + "    ports: [\"8080:80\"]\n",
			web + "    ports: [{target: 80, published: \"8080-8080\"}]\n",
		},
		"default next to a variable without a value": {
			web + "    labels: [\"traefik.http.routers.app.rule=Host(`app.${MISSING}`)\"]\n",
			web + "    labels: [\"traefik.http.routers.${NAME:-app}.rule=Host(`${HOST:-app}.${MISSING}`)\"]\n",
		},
		"default in a command next to a variable without a value": {
			"services:\n  web:\n    image: traefik:v3\n    command: [\"--entrypoints.web.address=:${MISSING}\"]\n",
			"services:\n  web:\n    image: traefik:v3\n    command: [\"--entrypoints.${NAME:-web}.address=:${MISSING}\"]\n",
		},
		"label without a value that a later one replaces": {
			web + "    labels: [\"traefik.http.routers.app.rule=new\"]\n",
			web + "    labels: [\"traefik.http.routers.${NAME:-app}.rule=${MISSING}\", \"traefik.http.routers.app.rule=new\"]\n",
		},
		"variable of a port in a label default": {
			web + "    ports: [\"${PORT}:80\"]\n    labels: [\"traefik.http.routers.app.rule=Host(`app`)\"]\n",
			web + "    ports: [\"${PORT}:80\"]\n    labels: [\"traefik.http.routers.app.rule=Host(`${PORT:-app}`)\"]\n",
		},
		"variable of a port in a network default": {
			web + "    ports: [\"${PORT}:80\"]\nnetworks:\n  default: {name: mesh}\n",
			web + "    ports: [\"${PORT}:80\"]\nnetworks:\n  default: {name: \"${PORT:-mesh}\"}\n",
		},
		"variable of a port in a command line": {
			"services:\n  web:\n    image: traefik:v3\n    ports: [\"${PORT}:80\"]\n    command: [\"--entrypoints.web.address=:${PORT}\", \"--entrypoints.x.address=:81\"]\n",
			"services:\n  web:\n    image: traefik:v3\n    ports: [\"${PORT}:80\"]\n    command: --entrypoints.web.address=:${PORT} --entrypoints.x.address=:${PORT:-81}\n",
		},
		"label map": {
			web + "    ports: [{target: 80, published: \"${PORT}\"}]\n    labels: [\"traefik.http.routers.app.rule=${PORT}\"]\n",
			web + "    ports: [{target: 80, published: \"${PORT}\"}]\n    labels: {traefik.http.routers.app.rule: \"${PORT}\"}\n",
		},
		"label that an empty later one replaces": {
			web + "    labels: [\"traefik.http.routers.app.rule=x\"]\n",
			web + "    labels: [\"traefik.http.routers.app.rule=x\", \"traefik.http.routers.${NAME:-app}.middlewares=${MISSING}\", \"traefik.http.routers.app.middlewares=\"]\n",
		},
		"external network with its own name": {
			web + "    networks: [mesh]\nnetworks:\n  mesh: {external: true}\n",
			web + "    networks: [mesh]\nnetworks:\n  mesh: {external: true, name: mesh}\n",
		},
		"host address of two networks": {
			web + "    ports: [\"[::1]:8080:80\"]\n    networks: [a, b]\nnetworks:\n  a: {}\n  b: {}\n",
			web + "    ports: [\"8080:80\"]\n    networks: [a, b]\nnetworks:\n" +
				"  a: {driver_opts: {com.docker.network.bridge.host_binding_ipv4: \"::1\"}}\n" +
				"  b: {driver_opts: {com.docker.network.bridge.host_binding_ipv4: \"0:0:0:0:0:0:0:1\"}}\n",
		},
		"label key set twice": {
			web + "    labels: [\"traefik.http.routers.r8080.rule=new\"]\n",
			web + "    labels: [\"traefik.http.routers.r${SET}.rule=new\", \"traefik.http.routers.r8080.rule=new\"]\n",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if want, got := parseFacts(t, test[0]), parseFacts(t, test[1]); !reflect.DeepEqual(got, want) {
				t.Fatalf("revision = %#v, want %#v", got, want)
			}
		})
	}
}

func TestParseProjectTakesLabelFromOverride(t *testing.T) {
	root := t.TempDir()
	primary := writeProjectCompose(t, root, "compose.yaml",
		"services:\n  web:\n    image: nginx\n    labels:\n      - traefik.http.routers.app.rule=old\n      - traefik.http.routers.${NAME}.rule=old\n")
	override := writeProjectCompose(t, root, "override.yaml",
		"services:\n  web:\n    labels:\n      - traefik.http.routers.app.rule=new\n")
	revision, err := composeparser.ParseProject(context.Background(), composeparser.ProjectInput{
		Primary: primary, Root: root, Overrides: []string{override}, Variables: map[string]string{"NAME": "app"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if routes := revision.Services[0].Routes; len(routes) != 1 || routes[0].Rule != "new" {
		t.Fatalf("routes = %#v, want the rule of the override", routes)
	}
}

func TestParseFileIdentifiesNetworksByName(t *testing.T) {
	const services = "services:\n  db: {image: postgres, networks: [data]}\n  web: {image: nginx, networks: [edge]}\n"
	for name, test := range map[string]struct {
		contents string
		want     [2]string
	}{
		"own networks":     {services + "networks: {data: {}, edge: {}}\n", [2]string{"data", "edge"}},
		"same name":        {services + "networks:\n  data: {external: true, name: shared}\n  edge: {external: true, name: shared}\n", [2]string{"data", "data"}},
		"same variable":    {services + "networks:\n  data: {name: \"${NET}\"}\n  edge: {name: \"${NET}\"}\n", [2]string{"data", "data"}},
		"other variable":   {services + "networks:\n  data: {name: \"${NET}\"}\n  edge: {name: \"${EDGE}\"}\n", [2]string{"data", "edge"}},
		"docker's network": {"services:\n  db: {image: postgres, network_mode: bridge}\n  web: {image: nginx, network_mode: bridge}\n", [2]string{"default bridge", "default bridge"}},
	} {
		t.Run(name, func(t *testing.T) {
			for index, service := range parseFacts(t, test.contents).Services {
				if !reflect.DeepEqual(service.Networks, []string{test.want[index]}) {
					t.Errorf("%s networks = %q, want %q", service.Name, service.Networks, test.want[index])
				}
			}
		})
	}
}

func TestParseFileKeepsLabelWithTheVariableOfAPort(t *testing.T) {
	revision := parseFacts(t, "services:\n  web:\n    image: nginx\n    ports: [\"${PORT}:80\"]\n    labels: [\"traefik.http.routers.app.rule=Host(`${PORT}`)\"]\n")
	if routes := revision.Services[0].Routes; len(routes) != 1 || routes[0].Rule != "Host(`${PORT}`)" {
		t.Fatalf("routes = %#v, want the rule as written", routes)
	}
}

func TestParseFileFollowsVolumesFrom(t *testing.T) {
	revision := parseFacts(t, `services:
  a: {image: x, volumes: ["/etc:/data", "/srv:/srv"]}
  b: {image: x, volumes_from: ["a:ro"]}
  c: {image: x, volumes_from: [b], volumes: ["/opt:/srv"]}
`)
	want := []graph.Mount{
		{Type: "bind", Source: "/etc", Target: "/data", ReadOnly: true, Sensitive: true},
		{Type: "bind", Source: "/opt", Target: "/srv"},
	}
	if got := revision.Services[2].Mounts; !reflect.DeepEqual(got, want) {
		t.Fatalf("mounts = %#v, want %#v", got, want)
	}
}

func TestParseFileKeepsPortNextToSymbolicPort(t *testing.T) {
	revision := parseFacts(t, "services:\n  web:\n    image: nginx\n    ports: [{published: 0xffff, target: 80}, \"${PORT}:81\"]\n")
	want := []graph.Binding{
		{Published: "${PORT}", Target: 81, Protocol: "tcp"},
		{Published: "65535", Target: 80, Protocol: "tcp"},
	}
	if got := revision.Services[0].Bindings; !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %#v, want %#v", got, want)
	}
}

func TestParseFileRejectsUnknownHostAccess(t *testing.T) {
	const web = "services:\n  web:\n    image: nginx\n"
	for name, test := range map[string][2]string{
		"volumes of another container": {web + "    volumes_from: [\"container:nas\"]\n", "unsupported Compose construct: services.web.volumes_from"},
		"volume bound to a variable": {
			web + "volumes:\n  data: {driver_opts: {type: none, o: bind, device: \"${DATA}\"}}\n",
			"parse compose file: unresolved boundary interpolation in volumes.data.driver_opts",
		},
		"dropped capability shares the port variable": {
			web + "    cap_add: [ALL]\n    cap_drop: [\"${PORT-SYS_ADMIN}\"]\n    ports: [\"${PORT}:80\"]\n",
			"parse compose file: unresolved boundary interpolation in services.web.cap_drop",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := composeparser.ParseFile(context.Background(), writeCompose(t, t.TempDir(), "compose.yaml", test[0]))
			var incomplete *composeparser.IncompleteError
			if !errors.As(err, &incomplete) || incomplete.Error() != test[1] {
				t.Fatalf("error = %v, want %q", err, test[1])
			}
		})
	}
}
