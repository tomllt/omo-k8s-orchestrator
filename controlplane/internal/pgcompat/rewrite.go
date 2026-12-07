package pgcompat

import (
	"strings"
)

// Rewrite converts dialect-neutral "?" placeholders to Postgres's "$1..$n"
// numbering. A "?" outside a single-quoted string literal, a double-quoted
// identifier or a "--" line comment becomes "$n"; inside those regions it
// stays literal. Already-numbered "$1" style placeholders pass through
// untouched.
func Rewrite(sql string) string {
	var b strings.Builder
	b.Grow(len(sql))
	n := 0
	for i := 0; i < len(sql); i++ {
		switch ch := sql[i]; ch {
		case '?':
			n++
			b.WriteByte('$')
			b.WriteString(itoa(n))
		case '\'':
			// Single-quoted string literal: '' is an escaped quote, a
			// trailing ' opens E'...' style continuation; both keep the
			// loop inside the literal until the closing quote.
			b.WriteByte(ch)
			i++
			for i < len(sql) {
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' {
						b.WriteString("''")
						i += 2
						continue
					}
					b.WriteByte('\'')
					break
				}
				b.WriteByte(sql[i])
				i++
			}
		case '"':
			// Double-quoted identifier: "" is an escaped quote, a trailing
			// " stays open until the closing quote.
			b.WriteByte(ch)
			i++
			for i < len(sql) {
				if sql[i] == '"' {
					if i+1 < len(sql) && sql[i+1] == '"' {
						b.WriteString(`""`)
						i += 2
						continue
					}
					b.WriteByte('"')
					break
				}
				b.WriteByte(sql[i])
				i++
			}
		case '-':
			if i+1 < len(sql) && sql[i+1] == '-' {
				// Line comment: everything up to the newline (inclusive) is
				// literal, so a "-- ?" never becomes a parameter; scanning
				// resumes on the next line.
				end := strings.IndexByte(sql[i:], '\n')
				if end < 0 {
					b.WriteString(sql[i:])
					return b.String()
				}
				end += i
				b.WriteString(sql[i : end+1])
				i = end
				continue
			}
			b.WriteByte(ch)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String()
}

// itoa renders a small positive integer; placeholder counts stay far below
// any boundary where the general algorithm would matter.
func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	digits := itoa(n / 10)
	return digits + string(rune('0'+n%10))
}
