package traefik_test

import (
	"reflect"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/traefik"
)

func TestEntryPoints(t *testing.T) {
	tests := map[string]struct {
		command []string
		want    []graph.EntryPoint
	}{
		"none": {command: []string{"--api", "--providers.docker=true"}},
		"current flags": {
			command: []string{
				"--entryPoints.web.address=:80", "--entrypoints.web.http.redirections.entrypoint.to=websecure",
				"--entrypoints.websecure.address=0.0.0.0:443/tcp", "--entrypoints.websecure.http.tls=true",
				"--entrypoints.dns.address=:53/udp", "--entrypoints.odd.address=:${PORT}",
			},
			want: []graph.EntryPoint{
				{Name: "dns", Port: "53", Protocol: "udp"},
				{Name: "odd", Port: "${PORT}", Protocol: "tcp"},
				{Name: "web", Port: "80", Protocol: "tcp", RedirectTo: "websecure"},
				{Name: "websecure", Port: "443", Protocol: "tcp", TLS: true},
			},
		},
		"certificate resolver turns TLS on": {
			command: []string{"--entrypoints.web.address=:443", "--entrypoints.web.http.tls.certresolver=le"},
			want:    []graph.EntryPoint{{Name: "web", Port: "443", Protocol: "tcp", TLS: true}},
		},
		"loopback listener": {
			command: []string{"--entrypoints.a.address=127.0.0.1:8080", "--entrypoints.b.address=[::1]:8081", "--entrypoints.c.address=[::]:8082"},
			want: []graph.EntryPoint{
				{Name: "a", Port: "8080", Protocol: "tcp", Loopback: true},
				{Name: "b", Port: "8081", Protocol: "tcp", Loopback: true},
				{Name: "c", Port: "8082", Protocol: "tcp"},
			},
		},
		"version 1 flags": {
			command: []string{
				"--entrypoints=Name:http Address::80 Redirect.EntryPoint:https",
				"--entryPoints=Name:https Address::443 TLS",
			},
			want: []graph.EntryPoint{
				{Name: "http", Port: "80", Protocol: "tcp", RedirectTo: "https"},
				{Name: "https", Port: "443", Protocol: "tcp", TLS: true},
			},
		},
		"case of a name": {
			command: []string{"--entrypoints.Web.address=:80", "--entrypoints.web.http.redirections.entrypoint.to=websecure"},
			want:    []graph.EntryPoint{{Name: "Web", Port: "80", Protocol: "tcp", RedirectTo: "websecure"}},
		},
		"one dash and the end of the flags": {
			command: []string{"-entrypoints.web.address=:80", "--", "--entrypoints.late.address=:81"},
			want:    []graph.EntryPoint{{Name: "web", Port: "80", Protocol: "tcp"}},
		},
		"options without an address": {command: []string{"--entrypoints.web.http.tls=true"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			if got := traefik.EntryPoints(test.command); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("EntryPoints() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestIsProxyImage(t *testing.T) {
	for image, want := range map[string]bool{
		"traefik": true, "traefik:v3.6": true, "docker.io/library/traefik@sha256:00": true,
		"registry.example:5000/mirror/traefik:v2": true, "traefik/whoami": false, "nginx": false, "": false,
	} {
		if got := traefik.IsProxyImage(image); got != want {
			t.Errorf("IsProxyImage(%q) = %t, want %t", image, got, want)
		}
	}
}
