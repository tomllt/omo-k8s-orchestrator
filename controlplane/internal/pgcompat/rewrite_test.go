package pgcompat

import (
	"strings"
	"testing"
)

// TestRewrite is the acceptance test for placeholder conversion: every "?" in
// SQL position becomes the next "$n", while a "?" inside a string literal, a
// double-quoted identifier or a line comment stays literal, and already
// numbered "$1" placeholders are untouched.
func TestRewrite(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain pairs", in: "SELECT id, email FROM users WHERE email = ? AND status = ?",
			want: "SELECT id, email FROM users WHERE email = $1 AND status = $2"},
		{name: "string literal keeps literal", in: "INSERT INTO audit_log (detail) VALUES ('what? no')",
			want: "INSERT INTO audit_log (detail) VALUES ('what? no')"},
		{name: "escaped quote keeps scanning inside the literal", in: "SELECT 'it''s ?' AS text, ? AS arg",
			want: "SELECT 'it''s ?' AS text, $1 AS arg"},
		{name: "double-quoted identifier keeps literal", in: `SELECT "weird?col" FROM tasks WHERE id = ?`,
			want: `SELECT "weird?col" FROM tasks WHERE id = $1`},
		{name: "line comment keeps literal and ends at the newline", in: "SELECT id -- find the row?\nFROM users WHERE id = ?",
			want: "SELECT id -- find the row?\nFROM users WHERE id = $1"},
		{name: "line comment at the end of input", in: "SELECT 1 -- trailing ?",
			want: "SELECT 1 -- trailing ?"},
		{name: "already-numbered placeholders untouched", in: "SELECT id FROM users WHERE id = $1 AND email = $2",
			want: "SELECT id FROM users WHERE id = $1 AND email = $2"},
		{name: "double dash alone is not a comment", in: "SELECT 1 - -2 WHERE id = ?",
			want: "SELECT 1 - -2 WHERE id = $1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Rewrite(tc.in)
			if got != tc.want {
				t.Fatalf("Rewrite(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestRewriteNumbersBeyondTen pins the numbering across the $9/$10 boundary,
// where a naive single-digit rewrite would produce "$10" out of order.
func TestRewriteNumbersBeyondTen(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 11; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteByte('?')
	}
	got := Rewrite(sb.String())
	if want := "$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11"; got != want {
		t.Fatalf("Rewrite(11 placeholders) = %q, want %q", got, want)
	}
}
