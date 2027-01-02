package caddyfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/caddyfile"
)

func TestParse(t *testing.T) {
	route := func(site, path, rule, upstream string, guards ...string) caddyfile.Route {
		return caddyfile.Route{Site: site, Path: path, Rule: rule, Upstream: upstream, Guards: guards}
	}
	tests := map[string]struct {
		content string
		want    []caddyfile.Route
	}{
		"site without braces": {
			content: "a.test\n\nreverse_proxy app:80\n",
			want:    []caddyfile.Route{route("a.test", "", "all requests", "app")},
		},
		"several addresses and upstreams": {
			content: "http://b.test:8080,\na.test a.test {\n\treverse_proxy http://app:80 other:80 app:81\n}\n",
			want: []caddyfile.Route{
				route("a.test, http://b.test:8080", "", "all requests", "app"),
				route("a.test, http://b.test:8080", "", "all requests", "other"),
			},
		},
		"upstreams in a block": {
			content: "{$DOMAIN} {\n\treverse_proxy /x/* {\n\t\tto app:80\n\t\theader_up Host {host}\n\t}\n\tphp_fastcgi php:9000\n}\n",
			want: []caddyfile.Route{
				route("{$DOMAIN}", "/x/*", "path /x/*", "app"),
				route("{$DOMAIN}", "", "all requests", "php"),
			},
		},
		"default order puts guards first": {
			content: "a.test {\n\treverse_proxy app:80\n\thandle /api/* {\n\t\treverse_proxy api:80\n\t}\n\trespond @ext 403\n\t@ext not remote_ip private_ranges\n\tbasic_auth {\n\t\t{$USER} {$HASH}\n\t}\n}\n",
			want: []caddyfile.Route{
				route("a.test", "", "all requests", "app", "basic_auth", "respond for @ext (not remote_ip private_ranges)"),
				route("a.test", "/api/*", "path /api/*", "api", "basic_auth"),
			},
		},
		"route keeps the written order": {
			content: "a.test {\n\troute {\n\t\treverse_proxy /open open:80\n\t\tforward_auth auth:9091 {\n\t\t\turi /verify\n\t\t}\n\t\treverse_proxy app:80\n\t}\n}\n",
			want: []caddyfile.Route{
				route("a.test", "/open", "path /open", "open"),
				route("a.test", "", "all requests", "app", "forward_auth auth:9091"),
			},
		},
		"matcher block and partial guard": {
			content: "a.test {\n\t@x {\n\t\tpath /a /b\n\t\tnot {\n\t\t\tmethod GET\n\t\t}\n\t}\n\thandle @x {\n\t\treverse_proxy app:80\n\t}\n\tbasicauth /admin/* {\n\t\tu h\n\t}\n}\n",
			want: []caddyfile.Route{
				route("a.test", "@x", "@x (path /a /b; not method GET)", "app", "basic_auth for path /admin/*"),
			},
		},
		"snippet with arguments": {
			content: "(proxy) {\n\timport guard\n\treverse_proxy {args[0]}:80\n}\n(guard) {\n\tbasic_auth {\n\t\tu h\n\t}\n}\na.test {\n\timport proxy app\n}\n",
			want:    []caddyfile.Route{route("a.test", "", "all requests", "app", "basic_auth")},
		},
		"quotes, comments, and heredocs hold no structure": {
			content: "{\n\temail a@b.test\n\torder rate_limit before basic_auth_x\n}\na.test { # {\n\trespond /a \"}\n reverse_proxy x:80\" 200\n\trespond /b <<END\n\t\t}\n\t\treverse_proxy y:80\n\t\tEND 200\n\treverse_proxy \\\n\t\tapp:80 # note\n}\n",
			want:    []caddyfile.Route{route("a.test", "", "all requests", "app")},
		},
		"no service upstream": {
			content: "a.test {\n\treverse_proxy unix//run/app.sock\n\thandle_errors {\n\t\treverse_proxy errors:80\n\t}\n}\n",
		},
		"empty": {content: "# nothing\n"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got, ok := caddyfile.Parse([]byte(test.content))
			if !ok {
				t.Fatal("Parse() rejected the file")
			}
			for index := range got {
				if len(got[index].Guards) == 0 {
					got[index].Guards = nil
				}
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Parse() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestParseRejectsWhatItCannotFollow(t *testing.T) {
	bomb := "(s0) {\n\tencode\n}\n"
	for index := 1; index < 30; index++ {
		previous, current := "s"+string(rune('a'+index-1)), "s"+string(rune('a'+index))
		if index == 1 {
			previous = "s0"
		}
		bomb += "(" + current + ") {\n" + strings.Repeat("\timport "+previous+"\n", 4) + "}\n"
	}
	tests := map[string]string{
		"file import":             "a.test {\n\timport auth.conf\n\treverse_proxy app:80\n}\n",
		"top-level import":        "import sites/*\n",
		"snippet that loops":      "(a) {\n\timport a\n}\na.test {\n\timport a\n}\n",
		"snippets that multiply":  bomb + "a.test {\n\timport s" + string(rune('a'+29)) + "\n}\n",
		"missing argument":        "(a) {\n\treverse_proxy {args[1]}\n}\na.test {\n\timport a app\n}\n",
		"argument range":          "(a) {\n\treverse_proxy {args[:]}\n}\na.test {\n\timport a app\n}\n",
		"changed directive order": "{\n\torder basic_auth after reverse_proxy\n}\na.test {\n\treverse_proxy app:80\n}\n",
		"variable upstream":       "a.test {\n\treverse_proxy {$BACKEND}\n}\n",
		"dynamic upstream":        "a.test {\n\treverse_proxy {\n\t\tdynamic a app 80\n\t}\n}\n",
		"variable directive":      "a.test {\n\t{$EXTRA}\n\treverse_proxy app:80\n}\n",
		"named route":             "&(shared) {\n\treverse_proxy app:80\n}\na.test {\n\tinvoke shared\n}\n",
		"open block":              "a.test {\n\treverse_proxy app:80\n",
		"open quote":              "a.test {\n\trespond \"x\n}\n",
		"stray brace":             "a.test {\n\thandle { reverse_proxy app:80 }\n}\n",
		"second site, no braces":  "a.test {\n}\nb.test\nreverse_proxy app:80\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			if routes, ok := caddyfile.Parse([]byte(content)); ok {
				t.Fatalf("Parse() = %#v, want a rejection", routes)
			}
		})
	}
}

func FuzzParse(f *testing.F) {
	f.Add("a.test {\n\troute {\n\t\treverse_proxy app:80\n\t}\n}\n")
	f.Add("(s) {\n\timport s\n}\na {\n\timport s\n\trespond <<E\n\tE\n}\n")
	f.Fuzz(func(_ *testing.T, content string) { caddyfile.Parse([]byte(content)) })
}
