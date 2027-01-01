package traefik_test

import (
	"reflect"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/traefik"
)

func TestRoutes(t *testing.T) {
	tests := map[string]struct {
		labels map[string]string
		want   []graph.Route
	}{
		"no router": {labels: map[string]string{"traefik.enable": "true", "traefik.port": "80", "com.example": "x"}},
		"http router": {
			labels: map[string]string{
				"traefik.enable":                                "true",
				"traefik.http.routers.app.rule":                 "Host(`a.example`)",
				"Traefik.HTTP.Routers.app.EntryPoints":          "websecure, web",
				"traefik.http.routers.app.middlewares":          "auth@file, ratelimit",
				"traefik.http.middlewares.auth.basicauth.users": "user:hash",
			},
			want: []graph.Route{{
				Router: "http/app", Rule: "Host(`a.example`)",
				EntryPoints: []string{"web", "websecure"}, Middlewares: []string{"auth@file", "ratelimit"},
			}},
		},
		"router without a rule": {
			labels: map[string]string{"traefik.http.routers.app.tls": "true"},
			want:   []graph.Route{{Router: "http/app", Rule: "default rule"}},
		},
		"tcp and udp routers": {
			labels: map[string]string{
				"traefik.tcp.routers.db.rule":         "HostSNI(`*`)",
				"traefik.udp.routers.dns.entrypoints": "dns",
			},
			want: []graph.Route{
				{Router: "tcp/db", Rule: "HostSNI(`*`)"},
				{Router: "udp/dns", Rule: "all traffic", EntryPoints: []string{"dns"}},
			},
		},
		"version 1 frontends": {
			labels: map[string]string{
				"traefik.frontend.rule":       "Host:a.example",
				"traefik.admin.frontend.rule": "Host:b.example",
			},
			want: []graph.Route{
				{Router: "frontend", Rule: "Host:a.example"},
				{Router: "frontend/admin", Rule: "Host:b.example"},
			},
		},
		"disabled": {
			labels: map[string]string{"traefik.enable": "false", "traefik.http.routers.app.rule": "Host(`a.example`)"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := traefik.Routes(test.labels); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Routes() = %#v, want %#v", got, test.want)
			}
		})
	}
}
