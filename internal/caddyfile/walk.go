package caddyfile

import (
	"maps"
	"net"
	"slices"
	"strings"
)

// scope is what applies to a request by the time it reaches a block.
type scope struct {
	paths    []string
	rules    []string
	guards   []string
	matchers map[string]string
}

type walker struct {
	site   string
	routes []Route
}

// walk collects the proxies of one block. Inside a route block directives run
// as written, so only guards above a proxy protect it.
func (walker *walker) walk(block []directive, current scope, literal bool) bool {
	current.matchers = maps.Clone(current.matchers)
	for _, item := range block {
		if strings.HasPrefix(item.name, "@") {
			current.matchers[item.name] = matcherText(item)
		}
	}
	nested, direct := slices.Clone(current.guards), slices.Clone(current.guards)
	if !literal {
		for _, item := range block {
			guard := guardText(item, current.matchers)
			if slices.Contains(sortedGuards, item.name) {
				nested = append(nested, guard)
			}
			if guard != "" {
				direct = append(direct, guard)
			}
		}
	}
	for _, item := range block {
		if literal {
			if guard := guardText(item, current.matchers); guard != "" {
				nested, direct = append(nested, guard), append(direct, guard)
			}
		}
		// A variable in this place could be any directive.
		if item.name == "invoke" || strings.HasPrefix(item.name, "{") {
			return false
		}
		switch item.name {
		case "handle", "handle_path", "route":
			inner := current.match(item, current.matchers)
			inner.guards = slices.Clone(nested)
			if !walker.walk(item.block, inner, item.name == "route") {
				return false
			}
		case "reverse_proxy", "php_fastcgi":
			inner := current.match(item, current.matchers)
			if !walker.proxy(item, inner, direct) {
				return false
			}
		}
	}
	return true
}

func (walker *walker) proxy(item directive, current scope, guards []string) bool {
	upstreams := item.args
	if _, matched := matcher(item, nil); matched {
		upstreams = upstreams[1:]
	}
	upstreams = slices.Clone(upstreams)
	for _, option := range item.block {
		switch option.name {
		case "to":
			upstreams = append(upstreams, option.args...)
		case "dynamic":
			return false
		}
	}
	rule := "all requests"
	if len(current.rules) > 0 {
		rule = strings.Join(current.rules, " and ")
	}
	var hosts []string
	for _, upstream := range upstreams {
		if strings.Contains(upstream.text, "{") {
			return false
		}
		if host := upstreamHost(upstream.text); host != "" && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	for _, host := range hosts {
		walker.routes = append(walker.routes, Route{
			Site: walker.site, Path: strings.Join(current.paths, " "), Rule: rule, Upstream: host, Guards: slices.Clone(guards),
		})
	}
	return true
}

func upstreamHost(address string) string {
	if scheme, rest, found := strings.Cut(address, "://"); found {
		address = rest
		if scheme == "unix" {
			return ""
		}
	}
	if strings.HasPrefix(address, "unix/") || strings.HasPrefix(address, "unix+") {
		return ""
	}
	address, _, _ = strings.Cut(address, "/")
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return address
}

// match narrows the scope by the request matcher of the directive.
func (current scope) match(item directive, matchers map[string]string) scope {
	current.paths, current.rules = slices.Clone(current.paths), slices.Clone(current.rules)
	rule, matched := matcher(item, matchers)
	if matched && rule != "" {
		current.paths = append(current.paths, item.args[0].text)
		current.rules = append(current.rules, rule)
	}
	return current
}

// matcher returns the text of a request matcher, which can only be the first
// argument. The rule is empty for a matcher that accepts every request.
func matcher(item directive, matchers map[string]string) (rule string, matched bool) {
	if len(item.args) == 0 {
		return "", false
	}
	first := item.args[0].text
	switch {
	case first == "*":
		return "", true
	case strings.HasPrefix(first, "/"):
		return "path " + first, true
	case strings.HasPrefix(first, "@"):
		return first + " (" + matchers[first] + ")", true
	}
	return "", false
}

// guardText describes a directive that can reject requests, or returns "".
func guardText(item directive, matchers map[string]string) string {
	rule, matched := matcher(item, matchers)
	rest := item.args
	if matched {
		rest = rest[1:]
	}
	name := item.name
	switch name {
	case "basicauth":
		name = "basic_auth"
	case "basic_auth":
	case "forward_auth":
		if len(rest) > 0 {
			name += " " + rest[0].text
		}
	case "abort", "error":
	case "respond":
		if !slices.ContainsFunc(slices.Concat(rest, statusArguments(item)), func(argument token) bool {
			return len(argument.text) == 3 && argument.text[0] == '4'
		}) {
			return ""
		}
	default:
		return ""
	}
	if rule != "" {
		name += " for " + rule
	}
	return name
}

func statusArguments(item directive) []token {
	for _, option := range item.block {
		if option.name == "status" {
			return option.args
		}
	}
	return nil
}

func matcherText(item directive) string {
	var conditions []string
	if len(item.args) > 0 {
		conditions = append(conditions, joinTokens(item.args))
	}
	var add func(prefix string, block []directive)
	add = func(prefix string, block []directive) {
		for _, condition := range block {
			text := strings.TrimSpace(prefix + condition.name + " " + joinTokens(condition.args))
			if len(condition.block) > 0 {
				add(text+" ", condition.block)
				continue
			}
			conditions = append(conditions, text)
		}
	}
	add("", item.block)
	return strings.Join(conditions, "; ")
}

func joinTokens(tokens []token) string {
	texts := make([]string, 0, len(tokens))
	for _, current := range tokens {
		texts = append(texts, strings.Join(strings.Fields(current.text), " "))
	}
	return strings.Join(texts, " ")
}
