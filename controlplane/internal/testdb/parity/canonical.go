package parity

import (
	"regexp"
	"strings"
)

// CanonicalType maps a declared SQLite type to the logical type used by
// CompareSchemas. The derived fixture must keep the semantic spelling:
//
//	INTEGER  integer columns (including Postgres bigint/bigserial)
//	TEXT     text/timestamptz/jsonb columns (SQLite storage is text)
//	BOOLEAN  boolean columns
//	NUMERIC(p,s) numeric columns
//	BLOB     bytea columns
//
// Unknown type names are compared as their normalised declared spelling.
// Postgres cross-dialect type mapping is deferred to task 4b.
func CanonicalType(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.Trim(s, `"`)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " (", "(")
	s = strings.ReplaceAll(s, "( ", "(")
	s = strings.ReplaceAll(s, " )", ")")
	s = strings.ReplaceAll(s, ", ", ",")

	if strings.HasPrefix(s, "timestamp") || s == "timestamptz" || s == "datetime" {
		return "timestamp"
	}
	if s == "date" {
		return "date"
	}
	if s == "time" || strings.HasPrefix(s, "time ") || strings.HasPrefix(s, "time(") {
		return "time"
	}

	base, args := splitType(s)
	switch base {
	case "integer", "int", "bigint", "smallint", "tinyint",
		"int2", "int4", "int8", "serial", "bigserial", "mediumint":
		return "integer"
	case "text", "varchar", "character varying", "char", "character",
		"clob", "nchar", "nvarchar", "native character", "varying character":
		return "text"
	case "boolean", "bool":
		return "boolean"
	case "json", "jsonb":
		return "json"
	case "blob", "bytea":
		return "blob"
	case "real", "double", "double precision", "float":
		return "real"
	case "numeric", "decimal":
		return numericType(args)
	case "uuid":
		return "uuid"
	}
	return s
}

func numericType(args string) string {
	args = strings.ReplaceAll(strings.TrimSpace(args), " ", "")
	if args == "" {
		return "numeric"
	}
	return "numeric(" + args + ")"
}

func splitType(s string) (base, args string) {
	open := strings.IndexByte(s, '(')
	close := strings.LastIndexByte(s, ')')
	if open >= 0 && close > open {
		return strings.TrimSpace(s[:open]), strings.TrimSpace(s[open+1 : close])
	}
	return strings.TrimSpace(s), ""
}

var (
	reMultiwWordCast = []*regexp.Regexp{
		regexp.MustCompile(`(?i)::\s*(?:timestamp|time)\s+(?:with|without)\s+time\s+zone`),
		regexp.MustCompile(`(?i)::\s*(?:character|bit)\s+varying`),
		regexp.MustCompile(`(?i)::\s*double\s+precision`),
	}
	reSimpleCast = regexp.MustCompile(`(?i)::\s*(?:"[^"]+"|[a-z_][a-z0-9_$.]*)(?:\s*\(\s*\d+(?:\s*,\s*\d+)?\s*\))?(?:\s*\[\s*\])*`)
	reEqAny      = regexp.MustCompile(`(?is)\b([a-z_][a-z0-9_$.]*)\s*=\s*any\s*\(\s*array\s*\[([^\[\]]*)\]\s*\)`)
	reNeAll      = regexp.MustCompile(`(?is)\b([a-z_][a-z0-9_$.]*)\s*<>\s*all\s*\(\s*array\s*\[([^\[\]]*)\]\s*\)`)
	rePunctSpace = regexp.MustCompile(`\s*([(),=<>!+\-*/%|.])\s*`)
)

// CanonicalCheck normalises a CHECK expression so the same constraint written
// in the DDL and in the derived fixture compares equal. It removes redundant
// outer parentheses, lowercases SQL outside string literals, and removes
// punctuation spacing. The cast/ANY/ALL handling is intentionally retained
// from the Postgres-capable version so task 3 can compare its derived fixture
// against these forms, but no Postgres loader is part of this task.
func CanonicalCheck(expr string) string {
	s := strings.TrimSpace(expr)
	s = stripCheckPrefix(s)
	s = strings.TrimSpace(strings.TrimSuffix(s, ";"))
	s = stripOuterParens(s)
	s = stripCasts(s)
	s = rewriteQuantifiers(s)
	s = mapOutsideStrings(s, func(part string) string {
		part = strings.NewReplacer(`"`, "", "`", "").Replace(part)
		return strings.ToLower(part)
	})
	s = strings.ReplaceAll(s, "!=", "<>")
	s = rePunctSpace.ReplaceAllString(s, "$1")
	s = strings.Join(strings.Fields(s), " ")
	s = stripOuterParens(s)
	return s
}

func stripCheckPrefix(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < len("check") || !strings.EqualFold(s[:len("check")], "check") {
		return s
	}
	if len(s) > len("check") && isIdentifierByte(s[len("check")]) {
		return s
	}
	return strings.TrimSpace(s[len("check"):])
}

func stripCasts(s string) string {
	return mapOutsideStrings(s, func(part string) string {
		for _, re := range reMultiwWordCast {
			part = re.ReplaceAllString(part, "")
		}
		for {
			next := reSimpleCast.ReplaceAllString(part, "")
			if next == part {
				return part
			}
			part = next
		}
	})
}

func rewriteQuantifiers(s string) string {
	s = reEqAny.ReplaceAllString(s, "$1 IN ($2)")
	s = reNeAll.ReplaceAllString(s, "$1 NOT IN ($2)")
	return s
}

func stripOuterParens(s string) string {
	for {
		s = strings.TrimSpace(s)
		if len(s) < 2 || s[0] != '(' || s[len(s)-1] != ')' {
			return s
		}
		depth := 0
		inString := false
		wrapsAll := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if inString {
				if c == '\'' {
					if i+1 < len(s) && s[i+1] == '\'' {
						i++
						continue
					}
					inString = false
				}
				continue
			}
			switch c {
			case '\'':
				inString = true
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 && i != len(s)-1 {
					wrapsAll = false
				}
			}
			if !wrapsAll {
				break
			}
		}
		if !wrapsAll || depth != 0 {
			return s
		}
		s = s[1 : len(s)-1]
	}
}

func mapOutsideStrings(s string, f func(string) string) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); {
		if s[i] != '\'' {
			i++
			continue
		}
		b.WriteString(f(s[start:i]))
		j := i + 1
		for j < len(s) {
			if s[j] != '\'' {
				j++
				continue
			}
			if j+1 < len(s) && s[j+1] == '\'' {
				j += 2
				continue
			}
			j++
			break
		}
		b.WriteString(s[i:j])
		i = j
		start = j
	}
	b.WriteString(f(s[start:]))
	return b.String()
}

func isIdentifierByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
