package caddyfile

import (
	"cmp"
	"slices"
	"strings"
)

// passing are the directives that hand every request on to the next one.
var passing = []string{
	"encode", "fs", "header", "log_append", "log_name", "log_skip", "map", "method", "push", "request_body",
	"request_header", "rewrite", "root", "skip_log", "templates", "tracing", "try_files", "uri", "vars",
}

// rewriting are the directives after which a request can match another matcher.
var rewriting = []string{
	"handle_path", "map", "method", "php_fastcgi", "request_header", "rewrite", "try_files", "uri", "vars",
}

func isHandle(item directive) bool { return item.name == "handle" || item.name == "handle_path" }

func isBlock(item directive) bool { return isHandle(item) || item.name == "route" }

// matcherKey names the matcher of a directive inside its block. It is empty for
// a directive that gets every request.
func matcherKey(item directive) string {
	if rule, _ := matcher(item, nil); rule == "" {
		return ""
	}
	return item.args[0].text
}

// answers reports whether the directive ends every request that it gets.
func answers(item directive) bool {
	switch item.name {
	case "abort", "error", "redir", "respond":
		return true
	case "reverse_proxy":
		return !slices.ContainsFunc(item.block, func(option directive) bool { return option.name == "handle_response" })
	case "handle", "handle_path", "route":
		// Only one of several handle blocks runs, so each of them has to answer.
		return slices.ContainsFunc(item.block, func(inner directive) bool {
			return matcherKey(inner) == "" && answers(inner)
		}) && !slices.ContainsFunc(item.block, func(inner directive) bool {
			return isBlock(inner) && !answers(inner)
		})
	}
	return false
}

// rewrites reports whether the directive can change a request and then hand it on.
func rewrites(item directive) bool {
	if item.name == "forward_auth" {
		// The answer of the auth service then sets headers of the request.
		return slices.ContainsFunc(item.block, func(option directive) bool { return option.name == "copy_headers" })
	}
	return !answers(item) && (slices.Contains(rewriting, item.name) || isBlock(item) && slices.ContainsFunc(item.block, rewrites))
}

// unreachable reports, by position, the handle blocks, route blocks, and proxies
// that get no request, because an earlier directive answers all of theirs. Only
// an equal matcher or none counts, so partly overlapping matchers stay.
func unreachable(block []directive, literal bool) map[int]bool {
	hidden := make(map[int]bool)
	answered := make(map[string]bool)
	// Of the handle blocks only the first match runs. So one of them settles the
	// requests of an equal one, but those of other directives only when none of
	// the handle blocks passes requests on.
	handled := make(map[string]bool)
	settled := !slices.ContainsFunc(block, func(item directive) bool { return isHandle(item) && !answers(item) })
	visit := func(index int) {
		item := block[index]
		key := matcherKey(item)
		switch {
		case isHandle(item) && handled[key]:
			hidden[index] = true
		case (isBlock(item) || item.name == "php_fastcgi") && (answered[""] || answered[key]):
			hidden[index] = true
		case item.name == "reverse_proxy":
			hidden[index] = answered[""] || answered[key]
			return
		case guardText(item, nil) == "" && answers(item):
			if isHandle(item) {
				handled[key] = true
			}
			if !isHandle(item) || settled {
				answered[key] = true
			}
		}
	}
	forgetMatchers := func() {
		answered = map[string]bool{"": answered[""]}
		if literal {
			handled = map[string]bool{"": handled[""]}
		}
	}
	if literal {
		for index, item := range block {
			visit(index)
			if rewrites(item) {
				forgetMatchers()
			}
		}
		return hidden
	}
	// The order in which Caddy runs them. Between blocks of one kind, the one
	// without a matcher runs last.
	for _, names := range [][]string{{"redir"}, {"handle", "handle_path"}, {"route"}, {"respond"}, {"reverse_proxy", "php_fastcgi"}} {
		for _, bare := range []bool{false, true} {
			for index, item := range block {
				if slices.Contains(names, item.name) && (matcherKey(item) == "") == bare {
					visit(index)
				}
			}
		}
		if slices.ContainsFunc(block, func(item directive) bool {
			return rewrites(item) && (slices.Contains(names, item.name) || names[0] == "redir" && !isBlock(item))
		}) {
			forgetMatchers()
		}
	}
	return hidden
}

// guardOrder is the order of the directives that can hold a guard.
var guardOrder = map[string]int{
	"basic_auth": 1, "basicauth": 1, "forward_auth": 2, "handle": 3, "handle_path": 4, "route": 5, "abort": 6, "error": 7, "respond": 8,
}

// inCaddyOrder returns the places of the directives that can hold a guard as Caddy sorts them
// outside a route block: by name, then the longest path first, and those
// without a matcher last. Other matchers keep the written order.
func inCaddyOrder(block []directive, matchers map[string]string) []int {
	var sorted []int
	for index, item := range block {
		if guardOrder[item.name] != 0 {
			sorted = append(sorted, index)
		}
	}
	slices.SortStableFunc(sorted, func(first, second int) int {
		left, right := block[first], block[second]
		if order := cmp.Compare(guardOrder[left.name], guardOrder[right.name]); order != 0 {
			return order
		}
		leftPath, rightPath := singlePath(left, matchers), singlePath(right, matchers)
		if leftPath == "" || rightPath == "" {
			return cmp.Compare(min(len(matcherKey(right)), 1), min(len(matcherKey(left)), 1))
		}
		leftStart, rightStart := strings.TrimSuffix(leftPath, "*"), strings.TrimSuffix(rightPath, "*")
		if leftStart == rightStart {
			return cmp.Compare(len(leftPath), len(rightPath))
		}
		return cmp.Or(cmp.Compare(len(rightStart), len(leftStart)), cmp.Compare(leftStart, rightStart))
	})
	return sorted
}

// runOrder is the written order inside a route block, and that of Caddy elsewhere.
func runOrder(block []directive, matchers map[string]string, literal bool) []int {
	if !literal {
		return inCaddyOrder(block, matchers)
	}
	written := make([]int, len(block))
	for index := range written {
		written[index] = index
	}
	return written
}

// singlePath returns the path that the matcher asks for, if it names just one.
func singlePath(item directive, matchers map[string]string) string {
	conditions, _ := matcher(item, matchers)
	if text, named := matchers[matcherKey(item)]; named {
		conditions = text
	}
	var paths []string
	for condition := range strings.SplitSeq(conditions, "; ") {
		if fields := strings.Fields(condition); len(fields) > 1 && fields[0] == "path" {
			paths = append(paths, fields[1:]...)
		}
	}
	if len(paths) != 1 {
		return ""
	}
	return paths[0]
}

// passes reports whether the directive hands requests on, apart from those that a
// guard rejects.
func passes(item directive) bool {
	if isBlock(item) {
		return !slices.ContainsFunc(item.block, func(inner directive) bool { return !passes(inner) })
	}
	return strings.HasPrefix(item.name, "@") || slices.Contains(passing, item.name) || guardText(item, nil) != ""
}

// passedGuards returns the guards of a block that hands the other requests on to
// the directives after it, such as a route block that holds only forward_auth.
func passedGuards(item directive, matchers map[string]string, outer ...string) []string {
	if !isBlock(item) || !passes(item) {
		return nil
	}
	if rule, _ := matcher(item, matchers); rule != "" {
		outer = append(slices.Clone(outer), rule)
	}
	matchers = withMatchers(item.block, matchers)
	var guards []string
	for _, index := range runOrder(item.block, matchers, item.name == "route") {
		inner := item.block[index]
		if guard := guardText(inner, matchers, outer...); guard != "" {
			guards = append(guards, guard)
		}
		guards = append(guards, passedGuards(inner, matchers, outer...)...)
	}
	return guards
}
