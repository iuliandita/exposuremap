package caddyfile

import "strings"

// token is one word of a Caddyfile. A quoted brace is text, not structure.
type token struct {
	text   string
	quoted bool
}

func (current token) opens() bool  { return current.text == "{" && !current.quoted }
func (current token) closes() bool { return current.text == "}" && !current.quoted }

// tokenize splits the content into logical lines with the quoting rules of the
// Caddyfile format. It reports false for an unterminated quote or heredoc.
func tokenize(content string) ([][]token, bool) {
	runes := []rune(strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n"))
	var lines [][]token
	var line []token
	endLine := func() {
		if len(line) > 0 {
			lines = append(lines, line)
			line = nil
		}
	}
	for index := 0; index < len(runes); {
		switch current := runes[index]; {
		case current == '\n':
			endLine()
			index++
		case current == ' ' || current == '\t' || current == '\r':
			index++
		case current == '\\' && index+1 < len(runes) && runes[index+1] == '\n':
			index += 2
		case current == '#':
			for index < len(runes) && runes[index] != '\n' {
				index++
			}
		case current == '"' || current == '`':
			text, next, ok := quotedToken(runes, index)
			if !ok {
				return nil, false
			}
			line = append(line, token{text: text, quoted: true})
			index = next
		case current == '<' && index+2 < len(runes) && runes[index+1] == '<' && !space(runes[index+2]):
			text, next, ok := heredocToken(runes, index+2)
			if !ok {
				return nil, false
			}
			line = append(line, token{text: text, quoted: true})
			index = next
		default:
			start := index
			for index < len(runes) && !space(runes[index]) {
				if runes[index] == '\\' && index+1 < len(runes) && runes[index+1] == '\n' {
					break
				}
				index++
			}
			line = append(line, token{text: string(runes[start:index])})
		}
	}
	endLine()
	return lines, true
}

func space(current rune) bool {
	return current == ' ' || current == '\t' || current == '\n' || current == '\r'
}

func quotedToken(runes []rune, start int) (text string, next int, ok bool) {
	quote := runes[start]
	var value strings.Builder
	for index := start + 1; index < len(runes); index++ {
		switch {
		case runes[index] == quote:
			return value.String(), index + 1, true
		case quote == '"' && runes[index] == '\\' && index+1 < len(runes) && runes[index+1] == '"':
			index++
			value.WriteRune('"')
		default:
			value.WriteRune(runes[index])
		}
	}
	return "", 0, false
}

// heredocToken reads up to the line that starts with the marker.
func heredocToken(runes []rune, start int) (text string, next int, ok bool) {
	end := start
	for end < len(runes) && runes[end] != '\n' {
		end++
	}
	marker := string(runes[start:end])
	if end == len(runes) || strings.ContainsAny(marker, " \t") {
		return "", 0, false
	}
	var value strings.Builder
	for index := end + 1; index < len(runes); {
		lineStart := index
		for index < len(runes) && (runes[index] == ' ' || runes[index] == '\t') {
			index++
		}
		rest := runes[index:]
		length := len([]rune(marker))
		if len(rest) >= length && string(rest[:length]) == marker && (len(rest) == length || space(rest[length])) {
			return value.String(), index + length, true
		}
		for index < len(runes) && runes[index] != '\n' {
			index++
		}
		index = min(index+1, len(runes))
		value.WriteString(string(runes[lineStart:index]))
	}
	return "", 0, false
}
