// Package caddyfile reads reverse-proxy routes from a Caddyfile.
package caddyfile

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	maxDepth      = 32
	maxDirectives = 20_000
)

// Route sends the matching requests of one site to one upstream host.
type Route struct {
	// Site lists the addresses of the site block.
	Site string
	// Path shows where the route applies, with matchers as written.
	Path string
	// Rule is Path with the definition of every named matcher.
	Rule     string
	Upstream string
	// Guards are the directives that can reject a request before it is proxied.
	Guards []string
}

type directive struct {
	name  string
	args  []token
	block []directive
}

// sortedGuards always run before the blocks and proxies next to them.
var sortedGuards = []string{"basic_auth", "basicauth", "forward_auth"}

// lateGuards run before a proxy next to them, but after handle and route blocks.
var lateGuards = []string{"abort", "error", "respond"}

// orderedNames are the directives whose place in the chain this package assumes.
var orderedNames = slices.Concat(sortedGuards, lateGuards, []string{
	"handle", "handle_path", "route", "reverse_proxy", "php_fastcgi",
})

// Parse returns the routes in file order. It reports false when the file holds
// something that it cannot follow exactly, such as an import of another file.
func Parse(content []byte) ([]Route, bool) {
	lines, ok := tokenize(string(content))
	if !ok {
		return nil, false
	}
	reader := &reader{lines: lines, snippets: map[string][][]token{}}
	sites, ok := reader.sites()
	if !ok {
		return nil, false
	}
	walker := &walker{}
	for _, site := range sites {
		walker.site = site.name
		if !walker.walk(site.block, scope{matchers: map[string]string{}}, false) {
			return nil, false
		}
	}
	return walker.routes, true
}

type reader struct {
	lines    [][]token
	snippets map[string][][]token
	count    int
}

// sites reads the global options, snippets, and site blocks.
func (reader *reader) sites() ([]directive, bool) {
	var sites []directive
	for position := 0; position < len(reader.lines); {
		line := reader.lines[position]
		first := line[0]
		switch {
		case first.opens():
			body, next, ok := blockLines(reader.lines, position)
			if !ok || len(line) != 1 || position != 0 || changesOrder(body) {
				return nil, false
			}
			position = next
		case !first.quoted && first.text == "import", strings.HasPrefix(first.text, "&("):
			return nil, false
		case !first.quoted && strings.HasPrefix(first.text, "(") && strings.HasSuffix(first.text, ")"):
			body, next, ok := blockLines(reader.lines, position)
			if !ok || len(line) != 2 {
				return nil, false
			}
			reader.snippets[first.text[1:len(first.text)-1]] = body
			position = next
		default:
			header := slices.Clone(line)
			for strings.HasSuffix(header[len(header)-1].text, ",") && position+1 < len(reader.lines) {
				position++
				header = append(header, reader.lines[position]...)
			}
			var body [][]token
			if header[len(header)-1].opens() {
				var ok bool
				if body, position, ok = blockLines(reader.lines, position); !ok {
					return nil, false
				}
				header = header[:len(header)-1]
			} else {
				// One site may leave out its braces, and then owns the whole file.
				if len(sites) > 0 {
					return nil, false
				}
				body, position = reader.lines[position+1:], len(reader.lines)
			}
			block, ok := reader.directives(body, nil, 0)
			if !ok {
				return nil, false
			}
			sites = append(sites, directive{name: siteName(header), block: block})
		}
	}
	return sites, true
}

// blockLines returns the lines inside the block that the line at start opens,
// and the position after the line that closes it.
func blockLines(lines [][]token, start int) (body [][]token, next int, ok bool) {
	if last := lines[start][len(lines[start])-1]; !last.opens() {
		return nil, 0, false
	}
	depth := 1
	for position := start + 1; position < len(lines); position++ {
		line := lines[position]
		if line[0].closes() {
			if depth--; depth == 0 {
				return lines[start+1 : position], position + 1, len(line) == 1
			}
			if len(line) != 1 {
				return nil, 0, false
			}
			continue
		}
		for index, current := range line {
			if current.closes() || current.opens() && index != len(line)-1 {
				return nil, 0, false
			}
		}
		if line[len(line)-1].opens() {
			depth++
		}
	}
	return nil, 0, false
}

// siteName joins the addresses in one order, because theirs has no meaning.
func siteName(header []token) string {
	var addresses []string
	for _, current := range header {
		for address := range strings.SplitSeq(current.text, ",") {
			if address != "" {
				addresses = append(addresses, address)
			}
		}
	}
	slices.Sort(addresses)
	return strings.Join(slices.Compact(addresses), ", ")
}

// changesOrder reports whether the global options move a directive whose
// position decides what guards a proxy.
func changesOrder(options [][]token) bool {
	return slices.ContainsFunc(options, func(line []token) bool {
		return line[0].text == "import" || line[0].text == "order" && slices.ContainsFunc(line[1:], func(current token) bool {
			return slices.Contains(orderedNames, current.text)
		})
	})
}

// argument matches the placeholders that an import fills in.
var argument = regexp.MustCompile(`\{args[.\[][^}]*\}|\{block[^}]*\}|\{blocks[^}]*\}`)

// directives builds the tree and replaces imports with the named snippets.
func (reader *reader) directives(lines [][]token, args []token, depth int) ([]directive, bool) {
	if depth > maxDepth {
		return nil, false
	}
	var result []directive
	for position := 0; position < len(lines); {
		if reader.count++; reader.count > maxDirectives {
			return nil, false
		}
		line, ok := fillArguments(lines[position], args)
		if !ok {
			return nil, false
		}
		var body [][]token
		next := position + 1
		hasBlock := line[len(line)-1].opens()
		if hasBlock {
			if body, next, ok = blockLines(lines, position); !ok {
				return nil, false
			}
			line = line[:len(line)-1]
		}
		position = next
		if len(line) == 0 || line[0].closes() {
			return nil, false
		}
		name := line[0].text
		if name == "import" {
			snippet, exists := [][]token(nil), false
			if len(line) > 1 {
				snippet, exists = reader.snippets[line[1].text]
			}
			if !exists || hasBlock {
				return nil, false
			}
			imported, ok := reader.directives(snippet, slices.Concat([]token{}, line[2:]), depth+1)
			if !ok {
				return nil, false
			}
			result = append(result, imported...)
			continue
		}
		block, ok := reader.directives(body, args, depth+1)
		if !ok {
			return nil, false
		}
		result = append(result, directive{name: name, args: line[1:], block: block})
	}
	return result, true
}

// fillArguments replaces {args[0]} in a snippet. Ranges are not supported.
func fillArguments(line, args []token) ([]token, bool) {
	result := slices.Clone(line)
	ok := true
	for index := range result {
		result[index].text = argument.ReplaceAllStringFunc(result[index].text, func(placeholder string) string {
			number := strings.TrimSuffix(strings.TrimLeft(strings.TrimPrefix(placeholder, "{args"), ".["), "}")
			position, err := strconv.Atoi(strings.TrimSuffix(number, "]"))
			if err != nil || position < 0 || position >= len(args) {
				ok = false
				return placeholder
			}
			return args[position].text
		})
	}
	return result, ok
}
