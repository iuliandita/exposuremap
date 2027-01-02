package analyze

import (
	"slices"
	"strings"
	"testing"

	"github.com/iuliandita/exposuremap/internal/graph"
)

func TestCompareExplainsFindingImpact(t *testing.T) {
	const (
		anyAddress   = "The port is bound on all host interfaces. Other machines may be able to connect, depending on routing and firewalls that this file does not show."
		loopbackOnly = "Only processes on the host and containers on the host network can connect to its published port."
		dockerAPI    = "Access to the Docker API allows starting a container that mounts the whole host filesystem. A compromise of this service normally means root on the host. A read-only mount does not restrict API requests."
	)
	loopback := graph.Binding{HostIP: "127.0.0.1", Published: "8080", Target: 80}
	wildcard := graph.Binding{Published: "8080", Target: 80}
	socket := graph.Mount{Type: "bind", Source: "/var/run/docker.sock", Target: "/var/run/docker.sock", ReadOnly: true}
	web := graph.Service{Name: "web", Networks: []string{"app"}}
	with := func(edit func(*graph.Service)) graph.Service {
		service := web
		edit(&service)
		return service
	}
	peers := []graph.Service{
		{Name: "cache", Networks: []string{"app"}},
		{Name: "db", Image: "postgres:16", Networks: []string{"app"}},
		{Name: "proxy", Networks: []string{"app"}, Bindings: []graph.Binding{{Published: "443", Target: 443}}},
		{Name: "other", Networks: []string{"separate"}, Bindings: []graph.Binding{{HostIP: "127.0.0.1", Published: "9000", Target: 9000}}},
	}
	peerImpact := "If `web` is compromised, it can connect to 3 services on shared networks: `cache` (no host port), `db` (data service, no host port), `proxy`."
	tests := map[string]struct {
		base, head graph.Service
		ruleID     string
		severity   string
		want       []string
	}{
		"new wildcard port": {
			base: web, head: with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleNewHostPort, severity: "medium", want: []string{anyAddress, peerImpact},
		},
		"new port on a service that controls the host": {
			base:   with(func(s *graph.Service) { s.Mounts = []graph.Mount{socket} }),
			head:   with(func(s *graph.Service) { s.Mounts = []graph.Mount{socket}; s.Bindings = []graph.Binding{loopback} }),
			ruleID: ruleNewHostPort, severity: "medium", want: []string{loopbackOnly, peerImpact, dockerAPI},
		},
		"widened binding": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleBindWidened, severity: "high", want: []string{anyAddress, peerImpact},
		},
		"host network": {
			base: web, head: with(func(s *graph.Service) { s.Networks = nil; s.HostNetwork = true }),
			ruleID: ruleHostNetwork, severity: "high", want: []string{
				"Every port its processes open is open on the host itself, with or without a `ports` entry.",
				"It can connect to anything that listens on the host's loopback address, including the loopback-only ports of `other`.",
			},
		},
		"docker socket": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback}; s.Mounts = []graph.Mount{socket} }),
			ruleID: ruleSensitiveHost, severity: "high", want: []string{dockerAPI, loopbackOnly},
		},
		"privileged": {
			base:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard}; s.Privileged = true }),
			ruleID: ruleSensitiveHost, severity: "high", want: []string{
				"Privileged mode gives the container all capabilities and access to the host's devices. A compromise of this service normally means root on the host.",
				anyAddress,
			},
		},
		"host capability": {
			base: with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			head: with(func(s *graph.Service) {
				s.Bindings = []graph.Binding{loopback}
				s.HostCapabilities = []string{"SYS_ADMIN"}
			}),
			ruleID: ruleSensitiveHost, severity: "high", want: []string{
				"`SYS_ADMIN` allows mounts and many other kernel administration calls. A process that runs as root in this container may be able to take over the host.",
				loopbackOnly,
			},
		},
		"data path behind a loopback port": {
			base:   with(func(s *graph.Service) { s.Networks = nil; s.Bindings = []graph.Binding{loopback} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{loopback} }),
			ruleID: ruleDataService, severity: "medium", want: []string{
				"`db` has no host port. If `web` is compromised, it can now be used to reach it.", loopbackOnly, peerImpact,
			},
		},
		"data path behind an open port": {
			base:   with(func(s *graph.Service) { s.Networks = nil; s.Bindings = []graph.Binding{wildcard} }),
			head:   with(func(s *graph.Service) { s.Bindings = []graph.Binding{wildcard} }),
			ruleID: ruleDataService, severity: "high", want: []string{
				"`db` has no host port. If `web` is compromised, it can now be used to reach it.", anyAddress, peerImpact,
			},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			base := normalizedRevision(append(slices.Clone(peers), test.base)...)
			head := normalizedRevision(append(slices.Clone(peers), test.head)...)
			findings := findingsForRule(Compare(base, head).Findings, test.ruleID)
			if len(findings) != 1 {
				t.Fatalf("findings = %#v, want one %s", findings, test.ruleID)
			}
			if findings[0].Severity != test.severity {
				t.Errorf("severity = %q, want %q", findings[0].Severity, test.severity)
			}
			if !slices.Equal(findings[0].Impact, test.want) {
				t.Errorf("impact =\n%q\nwant\n%q", findings[0].Impact, test.want)
			}
		})
	}
}

func TestCompareRatesPathToNewDataServiceLower(t *testing.T) {
	web := graph.Service{Name: "web", Networks: []string{"app"}, Bindings: []graph.Binding{{Published: "8080", Target: 80}}}
	db := graph.Service{Name: "db", Image: "postgres:16", Networks: []string{"app"}}
	elsewhere := db
	elsewhere.Networks = []string{"separate"}
	for name, test := range map[string]struct {
		base []graph.Service
		want string
	}{
		"existing data service": {[]graph.Service{web, elsewhere}, "high"},
		"new data service":      {[]graph.Service{web}, "medium"},
	} {
		t.Run(name, func(t *testing.T) {
			findings := Compare(normalizedRevision(test.base...), normalizedRevision(web, db)).Findings
			if len(findings) != 1 || findings[0].Severity != test.want {
				t.Fatalf("findings = %#v, want one with severity %s", findings, test.want)
			}
		})
	}
}

func TestPeerImpactLimitsTheList(t *testing.T) {
	services := []graph.Service{{Name: "web", Networks: []string{"app"}}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		services = append(services, graph.Service{Name: name, Networks: []string{"app"}})
	}
	head := normalizedRevision(services...)
	web := serviceIndex(head)["web"]
	want := "If `web` is compromised, it can connect to 7 services on shared networks: `a` (no host port), `b` (no host port), `c` (no host port), `d` (no host port), `e` (no host port) and 2 more."
	if got := peerImpact(head, web); !slices.Equal(got, []string{want}) {
		t.Fatalf("peerImpact() = %q", got)
	}
}

func TestBindingImpactNamesTheBoundAddresses(t *testing.T) {
	const others = " Other machines may be able to connect, depending on routing and firewalls that this file does not show."
	tests := map[string]struct {
		hosts []string
		want  string
	}{
		"unspecified":       {[]string{""}, "The port is bound on all host interfaces." + others},
		"IPv4 wildcard":     {[]string{"0.0.0.0"}, "The port is bound on all IPv4 addresses of the host." + others},
		"IPv6 wildcard":     {[]string{"::"}, "The port is bound on all IPv6 addresses of the host." + others},
		"both wildcards":    {[]string{"0.0.0.0", "::"}, "The port is bound on all host interfaces." + others},
		"one address":       {[]string{"192.0.2.1"}, "The port is bound on a specific host address." + others},
		"loopback and IPv4": {[]string{"127.0.0.1", "0.0.0.0"}, "The port is bound on all IPv4 addresses of the host." + others},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			bindings := make([]graph.Binding, 0, len(test.hosts))
			for _, host := range test.hosts {
				bindings = append(bindings, graph.Binding{HostIP: host, Published: "80", Target: 80})
			}
			if got := bindingImpact(bindings...); !slices.Equal(got, []string{test.want}) {
				t.Fatalf("bindingImpact() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompareReportsOnlyGainedHostCapabilities(t *testing.T) {
	service := func(privileged bool, capabilities ...string) graph.Revision {
		return normalizedRevision(graph.Service{
			Name: "web", Bindings: []graph.Binding{{Published: "8080", Target: 80}},
			Privileged: privileged, HostCapabilities: capabilities,
		})
	}
	tests := map[string]struct {
		base, head graph.Revision
		want       []string
	}{
		"only the new one":         {service(false, "SYS_ADMIN"), service(false, "SYS_ADMIN", "SYS_MODULE"), []string{"cap_add: SYS_MODULE"}},
		"unchanged":                {service(false, "SYS_ADMIN"), service(false, "SYS_ADMIN"), nil},
		"removed":                  {service(false, "SYS_ADMIN"), service(false), nil},
		"narrower than privileged": {service(true), service(false, "SYS_ADMIN"), nil},
		"covered by privileged":    {service(false), service(true, "SYS_ADMIN"), []string{"privileged: false -> true"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, finding := range Compare(test.base, test.head).Findings {
				got = append(got, finding.Evidence)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("evidence = %q, want %q", got, test.want)
			}
		})
	}
}

func TestCompareReportsWindowsHostMounts(t *testing.T) {
	tests := map[string]struct {
		mount    graph.Mount
		severity string
		impact   string
	}{
		"docker pipe":        {graph.Mount{Type: "npipe", Source: `\\.\pipe\docker_engine`}, "high", "Access to the Docker API"},
		"docker pipe, slash": {graph.Mount{Type: "bind", Source: "//./pipe/docker_engine"}, "high", "Access to the Docker API"},
		"system drive":       {graph.Mount{Type: "bind", Source: `C:\`}, "high", "A compromise of this service can read and change files across the whole `C:` drive"},
		"windows directory":  {graph.Mount{Type: "bind", Source: "c:/Windows/System32"}, "medium", "A compromise of this service can read and change the mounted host files under `C:\\Windows`"},
		"project directory":  {graph.Mount{Type: "bind", Source: `C:\Users\me\app`}, "", ""},
		"parent directory":   {graph.Mount{Type: "bind", Source: `C:\app\..\`}, "high", "A compromise of this service can read and change files across the whole `C:` drive"},
		"pipe to etc":        {graph.Mount{Type: "bind", Source: "//./pipe/../etc"}, "medium", "A compromise of this service can read and change the mounted host files under `/etc`"},
		"pipe to root":       {graph.Mount{Type: "bind", Source: "//./pipe/.."}, "high", "A compromise of this service can read and change files across the whole host filesystem"},
		"pipe to socket":     {graph.Mount{Type: "bind", Source: "//./pipe/../var/run/docker.sock"}, "high", "Access to the Docker API"},
		"other pipe":         {graph.Mount{Type: "npipe", Source: `\\.\pipe\other`}, "", ""},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			web := graph.Service{Name: "web", Bindings: []graph.Binding{{Published: "8080", Target: 80}}}
			mounted := web
			mounted.Mounts = []graph.Mount{test.mount}
			findings := Compare(normalizedRevision(web), normalizedRevision(mounted)).Findings
			if test.severity == "" {
				if len(findings) != 0 {
					t.Fatalf("findings = %#v, want none", findings)
				}
				return
			}
			if len(findings) != 1 || findings[0].Severity != test.severity || !strings.HasPrefix(findings[0].Impact[0], test.impact) {
				t.Fatalf("findings = %#v, want %s with impact %q", findings, test.severity, test.impact)
			}
		})
	}
}
