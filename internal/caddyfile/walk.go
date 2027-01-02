package caddyfile

import (
	"maps"
	"net"
	"slices"
	"strconv"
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
	current.matchers = withMatchers(block, current.matchers)
	hidden := unreachable(block, literal)
	// What runs before the handle blocks, the route blocks, and the proxies.
	handles, routes, direct := slices.Clone(current.guards), slices.Clone(current.guards), slices.Clone(current.guards)
	// Only one of several handle blocks runs, so a guard that one of them passes
	// on does not protect the next.
	passOn := func(item directive) {
		passed := passedGuards(item, current.matchers)
		direct = append(direct, passed...)
		if isHandle(item) || literal {
			routes = append(routes, passed...)
		}
		if literal && !isHandle(item) {
			handles = append(handles, passed...)
		}
	}
	if !literal {
		for _, item := range inCaddyOrder(block, current.matchers) {
			guard := guardText(item, current.matchers)
			if slices.Contains(sortedGuards, item.name) {
				handles, routes = append(handles, guard), append(routes, guard)
			}
			if guard != "" {
				direct = append(direct, guard)
			}
			passOn(item)
		}
	}
	for index, item := range block {
		if literal {
			if guard := guardText(item, current.matchers); guard != "" {
				handles, routes, direct = append(handles, guard), append(routes, guard), append(direct, guard)
			}
		}
		// A variable in this place could be any directive.
		if item.name == "invoke" || strings.HasPrefix(item.name, "{") {
			return false
		}
		if hidden[index] {
			continue
		}
		switch item.name {
		case "handle", "handle_path", "route":
			inner := current.match(item, current.matchers)
			inner.guards = slices.Clone(handles)
			if item.name == "route" {
				inner.guards = slices.Clone(routes)
			}
			if !walker.walk(item.block, inner, item.name == "route") {
				return false
			}
			if literal {
				passOn(item)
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

func withMatchers(block []directive, matchers map[string]string) map[string]string {
	result := make(map[string]string)
	maps.Copy(result, matchers)
	for _, item := range block {
		if strings.HasPrefix(item.name, "@") {
			result[item.name] = matcherText(item)
		}
	}
	return result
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
	return walker.responses(item, current, guards)
}

// responses collects the proxies that take over after an upstream has answered.
func (walker *walker) responses(item directive, current scope, guards []string) bool {
	matchers := withMatchers(item.block, nil)
	for _, option := range item.block {
		if option.name != "handle_response" {
			continue
		}
		inner := current.match(option, matchers)
		inner.guards = guards
		inner.paths = slices.Insert(inner.paths, len(current.paths), "handle_response")
		rule := "any response"
		if len(inner.rules) > len(current.rules) {
			rule = "response " + inner.rules[len(current.rules)]
		}
		inner.rules = append(slices.Clone(current.rules), rule)
		if !walker.walk(option.block, inner, false) {
			return false
		}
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

// guardText describes a directive that can reject requests, or returns "". The
// outer rules are those of the blocks around it.
func guardText(item directive, matchers map[string]string, outer ...string) string {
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
		if status := respondStatus(item, rest); len(status) != 3 || status[0] != '4' {
			return ""
		}
	default:
		return ""
	}
	if rule != "" {
		outer = append(slices.Clone(outer), rule)
	}
	if len(outer) > 0 {
		name += " for " + strings.Join(outer, " and ")
	}
	return name
}

// respondStatus returns the status code. A single argument is the code when it
// is a number of three digits, and the body otherwise.
func respondStatus(item directive, arguments []token) string {
	status := ""
	if len(arguments) > 0 {
		status = arguments[len(arguments)-1].text
	}
	if _, err := strconv.Atoi(status); err != nil {
		status = ""
	}
	for _, option := range item.block {
		if option.name == "status" && len(option.args) > 0 {
			status = option.args[0].text
		}
	}
	return status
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
