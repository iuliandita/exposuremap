package caddyfile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/caddyfile"
)

// The order was checked against "caddy adapt" 2.11 with generated files.
func TestParseFollowsTheOrderInWhichCaddyAnswers(t *testing.T) {
	const auth = "forward_auth auth:9000 {\nuri /x\n}\n"
	tests := map[string]struct {
		content string
		want    []string
	}{
		"equal handle blocks": {
			content: "handle /a/* {\nreverse_proxy app\n}\nhandle /a/* {\nreverse_proxy hidden\n}\nhandle /b/* {\nheader X y\n}",
			want:    []string{"app"},
		},
		"equal handle blocks, first one passes on": {
			content: "handle /a/* {\nheader X y\n}\nhandle /a/* {\nreverse_proxy app\n}",
			want:    []string{"app"},
		},
		"handle that another handle passes by": {
			content: "handle {\nreverse_proxy app\n}\nhandle /a/* {\nheader X y\n}\nreverse_proxy rest",
			want:    []string{"app", "rest"},
		},
		"handle blocks that answer everything": {
			content: "handle {\nreverse_proxy app\n}\nhandle /a/* {\nrespond ok\n}\nreverse_proxy hidden",
			want:    []string{"app"},
		},
		"redirect with the same matcher": {
			content: "reverse_proxy /old/* hidden\nredir /old/* /new 302\nreverse_proxy app",
			want:    []string{"app"},
		},
		"redirect and a rewrite": {
			content: "redir /old/* /new 302\nrewrite /x /old/x\nreverse_proxy /old/* app",
			want:    []string{"app"},
		},
		"written order": {
			content: "route {\nreverse_proxy /a/* app\nredir * /new\nhandle {\nreverse_proxy hidden\n}\n}",
			want:    []string{"app"},
		},
		"written order with a rewrite": {
			content: "route {\nredir /a/* /new\nrewrite * /a/x\nreverse_proxy /a/* app\n}",
			want:    []string{"app"},
		},
		"guard in a route block": {
			content: "route {\n" + auth + "}\nreverse_proxy app",
			want:    []string{"app: forward_auth auth:9000"},
		},
		"guard in a route block below the proxy": {
			content: "route {\nreverse_proxy /a/* app\nroute {\n" + auth + "}\nroute {\nreverse_proxy late\n}\n}",
			want:    []string{"app", "late: forward_auth auth:9000"},
		},
		"guard in a handle block": {
			content: "handle /a/* {\nabort /a/b\n}\nhandle /b/* {\nreverse_proxy b\n}\nroute {\nreverse_proxy app\n}",
			want:    []string{"b", "app: abort for path /a/* and path /a/b"},
		},
		"guard of a block that answers": {
			content: "handle /a/* {\n" + auth + "reverse_proxy a\n}\nreverse_proxy app",
			want:    []string{"a: forward_auth auth:9000", "app"},
		},
		"guards in the order of Caddy": {
			content: "respond /x 403\nabort /x\n@long path /longer/*\n@get method GET\nforward_auth g1\nforward_auth /b/* g3\nforward_auth @long g4\nforward_auth @get g2\nbasic_auth /x {\nu h\n}\nreverse_proxy app",
			want: []string{"app: basic_auth for path /x, forward_auth g4 for @long (path /longer/*), forward_auth g3 for path /b/*, " +
				"forward_auth g2 for @get (method GET), forward_auth g1, abort for path /x, respond for path /x"},
		},
		"guards that a handle block passes on": {
			content: "handle {\nrespond /x 403\nforward_auth g1\n}\nreverse_proxy app",
			want:    []string{"app: forward_auth g1, respond for path /x"},
		},
		"guards in the written order": {
			content: "route {\nrespond /x 403\nforward_auth g1\nreverse_proxy app\n}",
			want:    []string{"app: respond for path /x, forward_auth g1"},
		},
		"header that an auth service sets": {
			content: "@user header X-User *\nredir @user /first\nforward_auth g1 {\ncopy_headers X-User\n}\nreverse_proxy @user app",
			want:    []string{"app: forward_auth g1"},
		},
		"guard in a handle block that gets no request": {
			content: "handle /a/* {\nrespond ok\n}\nhandle /a/* {\nforward_auth g1\n}\nreverse_proxy app",
			want:    []string{"app"},
		},
		"guard in an earlier route block": {
			content: "route {\nforward_auth g1\n}\nroute /a/* {\nreverse_proxy early\n}\nroute {\nreverse_proxy app\n}",
			want:    []string{"early", "app: forward_auth g1"},
		},
		"status and body": {
			content: "respond /a \"403\" 200\nrespond /b 403\nrespond /c \"no\" 404\nrespond /d \"4xx\"\nreverse_proxy app",
			want:    []string{"app: respond for path /b, respond for path /c"},
		},
		"response handler": {
			content: "reverse_proxy app {\n@e status 500\nhandle_response @e {\nreverse_proxy spare\n}\n}",
			want:    []string{"app", "spare when response @e (status 500)"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			routes, ok := caddyfile.Parse([]byte("a.test {\n" + test.content + "\n}\n"))
			if !ok {
				t.Fatal("Parse() rejected the file")
			}
			var got []string
			for _, route := range routes {
				text := route.Upstream
				if strings.Contains(route.Rule, "response") {
					text += " when " + route.Rule
				}
				if len(route.Guards) > 0 {
					text += ": " + strings.Join(route.Guards, ", ")
				}
				got = append(got, text)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("routes = %q, want %q", got, test.want)
			}
		})
	}
}
