package parity

import "strings"

// extractSQLiteChecks returns the raw expressions inside every CHECK (...) in
// a CREATE TABLE statement. SQLite does not expose CHECK constraints through a
// PRAGMA, so the DDL stored in sqlite_master is the only source. The scanner
// skips string literals, quoted identifiers and comments, and accepts both
// column-level and table-level CHECKs.
func extractSQLiteChecks(createSQL string) []string {
	var checks []string
	s := createSQL
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\'':
			i = skipSingleQuoted(s, i)
		case s[i] == '"':
			i = skipQuoted(s, i, '"')
		case s[i] == '`':
			i = skipQuoted(s, i, '`')
		case s[i] == '[':
			i = skipBracketed(s, i)
		case strings.HasPrefix(s[i:], "--"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				i = len(s)
			} else {
				i += 2 + end + 2
			}
		default:
			if isWordAt(s, i, "CHECK") {
				j := i + len("CHECK")
				for j < len(s) && isSpaceByte(s[j]) {
					j++
				}
				if j < len(s) && s[j] == '(' {
					if inner, end, ok := readBalancedParen(s, j); ok {
						if strings.TrimSpace(inner) != "" {
							checks = append(checks, inner)
						}
						i = end
						continue
					}
				}
			}
			i++
		}
	}
	return checks
}

func readBalancedParen(s string, open int) (inner string, end int, ok bool) {
	if open >= len(s) || s[open] != '(' {
		return "", open, false
	}
	depth := 0
	for i := open; i < len(s); {
		switch {
		case s[i] == '\'':
			i = skipSingleQuoted(s, i)
			continue
		case s[i] == '"':
			i = skipQuoted(s, i, '"')
			continue
		case s[i] == '`':
			i = skipQuoted(s, i, '`')
			continue
		case s[i] == '(':
			depth++
		case s[i] == ')':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1, true
			}
		}
		i++
	}
	return "", len(s), false
}

func skipSingleQuoted(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] != '\'' {
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '\'' {
			i += 2
			continue
		}
		return i + 1
	}
	return len(s)
}

func skipQuoted(s string, start int, quote byte) int {
	i := start + 1
	for i < len(s) {
		if s[i] == quote {
			if i+1 < len(s) && s[i+1] == quote {
				i += 2
				continue
			}
			return i + 1
		}
		i++
	}
	return len(s)
}

func skipBracketed(s string, start int) int {
	i := start + 1
	for i < len(s) {
		if s[i] == ']' {
			return i + 1
		}
		i++
	}
	return len(s)
}

func isWordAt(s string, start int, word string) bool {
	if start+len(word) > len(s) || !strings.EqualFold(s[start:start+len(word)], word) {
		return false
	}
	if start > 0 && isIdentifierByte(s[start-1]) {
		return false
	}
	if start+len(word) < len(s) && isIdentifierByte(s[start+len(word)]) {
		return false
	}
	return true
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}
