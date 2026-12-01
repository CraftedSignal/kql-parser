package kql

import (
	"regexp"
	"strings"
	"testing"
)

func TestRegexRewriteRejectsAnyProtectedMatchOverlap(t *testing.T) {
	pattern := regexp.MustCompile(`(?s)begin.*?end`)
	for _, query := range []string{
		`begin "literal" end`,
		`begin 'literal' end`,
		`begin /* comment */ end`,
		"begin // comment\n end",
		`"begin literal end"`,
	} {
		t.Run(query, func(t *testing.T) {
			protection := newTypedProtection(query)
			if got := markedRegexLiterals(query, pattern, "changed", protection, nil); got != query {
				t.Fatalf("marked rewrite crossed protected bytes: got %q, want %q", got, query)
			}
			if len(protection.markers) != 0 {
				t.Fatalf("blocked rewrite recorded an origin: %+v", protection.markers)
			}
			if got := replaceRegexOutsideProtected(query, pattern, "changed", nil); got != query {
				t.Fatalf("regex rewrite crossed protected bytes: got %q, want %q", got, query)
			}
		})
	}
}

func TestRegexRewriteStillAllowsUnprotectedMatches(t *testing.T) {
	query := `begin plain end`
	pattern := regexp.MustCompile(`begin.*?end`)
	protection := newTypedProtection(query)
	marked := markedRegexLiterals(query, pattern, "changed", protection, nil)
	if len(protection.markers) != 1 || !strings.HasSuffix(marked, "changed") {
		t.Fatalf("unprotected marked rewrite was lost: %q, markers=%+v", marked, protection.markers)
	}
	if got := replaceRegexOutsideProtected(query, pattern, "changed", nil); got != "changed" {
		t.Fatalf("unprotected rewrite = %q, want changed", got)
	}
}
