package compose_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	composeparser "github.com/iuliandita/exposuremap/internal/compose"
)

func TestParseFileReadsCaddyfileRoutes(t *testing.T) {
	const caddyfile = "a.test {\n\tbasic_auth {\n\t\tu h\n\t}\n\treverse_proxy app:80 web-alias:80 outside:80\n\treverse_proxy app:81\n}\n"
	const upstreams = "  app:\n    image: example/app\n  web:\n    image: example/web\n    networks: {default: {aliases: [web-alias]}}\n"
	tests := map[string]struct {
		proxy  string
		extra  string
		file   string
		unread bool
	}{
		"file mount":          {proxy: "image: caddy:2\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile:ro]", file: "Caddyfile"},
		"directory mount":     {proxy: "image: caddy:2\n    volumes: [./conf:/etc/caddy]", file: "conf/Caddyfile"},
		"custom image":        {proxy: "image: example/proxy\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile]", file: "Caddyfile"},
		"path in the command": {proxy: "image: caddy:2\n    command: caddy run --config /srv/c\n    volumes: [./Caddyfile:/srv/c]", file: "Caddyfile"},
		"compose config":      {proxy: "image: caddy:2\n    configs: [{source: main, target: /etc/caddy/Caddyfile}]", extra: "configs:\n  main:\n    file: ./Caddyfile\n", file: "Caddyfile"},
		"missing file":        {proxy: "image: caddy:2\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile]", unread: true},
		"no mount":            {proxy: "image: caddy:2", file: "Caddyfile", unread: true},
		"outside the root":    {proxy: "image: caddy:2\n    volumes: [../Caddyfile:/etc/caddy/Caddyfile]", file: "Caddyfile", unread: true},
		"absolute path":       {proxy: "image: caddy:2\n    volumes: [/srv/Caddyfile:/etc/caddy/Caddyfile]", file: "Caddyfile", unread: true},
		"hidden by a volume":  {proxy: "image: caddy:2\n    volumes: [./conf:/etc, data:/etc/caddy]", extra: "volumes:\n  data: {}\n", file: "conf/caddy/Caddyfile", unread: true},
		"another format":      {proxy: "image: caddy:2\n    command: caddy run --adapter json5\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile]", file: "Caddyfile", unread: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			if test.file != "" {
				path := filepath.Join(directory, test.file)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(caddyfile), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := writeCompose(t, directory, "compose.yaml", "services:\n  proxy:\n    "+test.proxy+"\n"+upstreams+test.extra)
			revision, err := composeparser.ParseFile(context.Background(), path)
			if err != nil {
				t.Fatalf("ParseFile() error = %v", err)
			}
			if got := slices.Equal(revision.UnreadProxies, []string{"proxy"}); got != test.unread {
				t.Fatalf("unread proxies = %v, want unread %v", revision.UnreadProxies, test.unread)
			}
			var got []string
			for _, service := range revision.Services {
				for _, route := range service.Routes {
					if route.Proxy != "proxy" || route.Rule != "all requests" || !slices.Equal(route.Middlewares, []string{"basic_auth"}) {
						t.Errorf("route = %#v", route)
					}
					got = append(got, service.Name+" "+route.Router)
				}
			}
			want := []string{"app caddy/a.test", "app caddy/a.test+", "web caddy/a.test"}
			if test.unread {
				want = nil
			}
			if !slices.Equal(got, want) {
				t.Fatalf("routes = %q, want %q", got, want)
			}
		})
	}
}

func TestParseFileRejectsSymlinkedCaddyfile(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "real"), []byte("a.test {\n\treverse_proxy proxy:80\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(directory, "Caddyfile")); err != nil {
		t.Fatal(err)
	}
	path := writeCompose(t, directory, "compose.yaml", "services:\n  proxy:\n    image: caddy:2\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile]\n")
	revision, err := composeparser.ParseFile(context.Background(), path)
	if err != nil || !slices.Equal(revision.UnreadProxies, []string{"proxy"}) || len(revision.Services[0].Routes) != 0 {
		t.Fatalf("revision = %#v, error = %v, want an unread proxy", revision, err)
	}
}

func TestParseFileResolvesIncludedCaddyfileFromItsOwnProject(t *testing.T) {
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, site := range map[string]string{"Caddyfile": "wrong.test", "sub/Caddyfile": "right.test"} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(site+" {\n\treverse_proxy app:80\n}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeCompose(t, directory, "sub/compose.yaml", "services:\n  proxy:\n    image: caddy:2\n    volumes: [./Caddyfile:/etc/caddy/Caddyfile]\n  app:\n    image: example/app\n")
	path := writeCompose(t, directory, "compose.yaml", "include: [sub/compose.yaml]\n")
	revision, err := composeparser.ParseFile(context.Background(), path)
	if err != nil {
		t.Fatalf("ParseFile() error = %v", err)
	}
	if routes := revision.Services[0].Routes; len(routes) != 1 || routes[0].Router != "caddy/right.test" {
		t.Fatalf("routes = %#v, want the included Caddyfile", routes)
	}
}
