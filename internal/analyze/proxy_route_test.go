package analyze

import (
	"slices"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/report"
)

func TestCompareReportsProxyRouteChanges(t *testing.T) {
	web := func(name string, routes ...graph.Route) graph.Revision {
		return normalizedRevision(graph.Service{Name: name, Image: "app", Networks: []string{"proxy"}, Routes: routes})
	}
	guarded := graph.Route{Router: "http/app", Rule: "Host(`a`)", EntryPoints: []string{"web"}, Middlewares: []string{"auth"}}
	open := graph.Route{Router: "http/app", Rule: "Host(`a`)", EntryPoints: []string{"web"}}
	legacy := graph.Route{Router: "frontend", Rule: "Host:a"}
	second := graph.Route{Router: "http/b", Rule: "Host(`b`)"}
	onProxy := func(proxy, router string) graph.Route {
		return graph.Route{Proxy: proxy, Router: router, Rule: "all requests"}
	}
	onA, onB := onProxy("one", "caddy/a"), onProxy("two", "caddy/b")
	movedA, movedB := onProxy("one", "caddy/c"), onProxy("two", "caddy/d")
	const guardedLabel, openLabel = "http/app: Host(`a`); entrypoints web; middlewares auth", "http/app: Host(`a`); entrypoints web"
	tests := map[string]struct {
		base, head graph.Revision
		want       []report.Change
	}{
		"unchanged": {web("web", guarded), web("web", guarded), []report.Change{}},
		"renamed":   {web("old", guarded), web("web", guarded), []report.Change{}},
		"added": {web("web"), web("web", open), []report.Change{
			{Kind: report.ChangeProxyRouteAdded, Source: "web", Base: "no enabled router http/app", Head: openLabel}}},
		"removed": {web("web", open), web("web"), []report.Change{
			{Kind: report.ChangeProxyRouteRemoved, Source: "web", Base: openLabel, Head: "no enabled router http/app"}}},
		"lost its middleware": {web("web", guarded), web("web", open), []report.Change{
			{Kind: report.ChangeProxyRouteChanged, Source: "web", Base: guardedLabel, Head: openLabel}}},
		"moved to new label syntax": {web("web", legacy), web("web", open), []report.Change{
			{Kind: report.ChangeProxyRouteChanged, Source: "web", Base: "frontend: Host:a", Head: openLabel}}},
		"one site renamed on each of two proxies": {web("web", onA, onB), web("web", movedA, movedB), []report.Change{
			{Kind: report.ChangeProxyRouteChanged, Source: "web", Base: "caddy/a: all requests", Head: "caddy/c: all requests"},
			{Kind: report.ChangeProxyRouteChanged, Source: "web", Base: "caddy/b: all requests", Head: "caddy/d: all requests"}}},
		"moved to another proxy": {web("web", onA), web("web", movedB), []report.Change{
			{Kind: report.ChangeProxyRouteChanged, Source: "web", Base: "caddy/a: all requests", Head: "caddy/d: all requests"}}},
		"ambiguous replacement": {web("web", legacy), web("web", open, second), []report.Change{
			{Kind: report.ChangeProxyRouteAdded, Source: "web", Base: "no enabled router http/app", Head: openLabel},
			{Kind: report.ChangeProxyRouteAdded, Source: "web", Base: "no enabled router http/b", Head: "http/b: Host(`b`)"},
			{Kind: report.ChangeProxyRouteRemoved, Source: "web", Base: "frontend: Host:a", Head: "no enabled router frontend"}}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got := Compare(test.base, test.head)
			for index := range got.Changes {
				got.Changes[index].Note = "" // covered by TestProxyRouteChangesExplainTheirMeaning
			}
			if !slices.Equal(got.Changes, test.want) || len(got.Findings) != 0 {
				t.Fatalf("analysis = %#v, want changes %#v and no findings", got, test.want)
			}
		})
	}
}
