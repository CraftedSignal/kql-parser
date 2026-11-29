package kql

import (
	"context"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

// Microsoft TokenParser requires a keyword to end before any identifier char.
// Preserve this parser's established single-word `matches` extension as well.
func TestMatchesRegexKeywordBoundary(t *testing.T) {
	for _, rhs := range []string{"regexPattern", "regex_", "regex0", "regexa", "regexZ"} {
		t.Run(rhs, func(t *testing.T) {
			query := "T | where Message matches " + rhs
			results := []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)}
			for _, r := range results {
				if len(r.Errors) != 0 || len(r.Conditions) != 1 {
					t.Fatalf("%s: %#v", query, r)
				}
				c := r.Conditions[0]
				if c.Operator != "matches" || c.ValueReference != rhs || c.RHS == nil || c.RHS.Source != rhs {
					t.Errorf("RHS spelling changed: %#v", c)
				}
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
				if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != "matches" || r.Conditions[0].ValueReference != rhs {
					t.Errorf("semantic RHS changed: %#v", r)
				}
			}
			lexer := NewKQLLexer(antlr.NewInputStream("matches " + rhs))
			if token := lexer.NextToken(); token.GetTokenType() != KQLLexerMATCHES {
				t.Errorf("keyword consumed RHS prefix: %s", token.GetText())
			}
			if token := lexer.NextToken(); token.GetText() != rhs {
				t.Errorf("lexer lost RHS: %s", token.GetText())
			}
		})
	}
}

func TestMatchesRegexCanonicalOperator(t *testing.T) {
	for _, ws := range []string{" ", "  ", "\t", "\n", "\r\n", "\f"} {
		for _, rhs := range []string{`"a.*b"`, `"regexPattern"`, `regexPattern`, `['regexPattern']`, `("a.*b")`, `"matches  regex"`} {
			query := "T | where Message matches" + ws + "regex " + rhs
			r := ExtractConditions(query)
			if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != "matches regex" {
				t.Fatalf("%q: %#v", query, r)
			}
			c := r.Conditions[0]
			if c.RHS == nil || c.RHS.Source != rhs {
				t.Errorf("authored operand changed for %q: %#v", query, c.RHS)
			}
			if rhs == `regexPattern` || rhs == `['regexPattern']` {
				if c.ValueReference != "regexPattern" {
					t.Errorf("reference changed: %#v", c)
				}
			} else {
				want := "a.*b"
				if rhs == `"regexPattern"` {
					want = "regexPattern"
				}
				if rhs == `"matches  regex"` {
					want = "matches  regex"
				}
				if c.Value != want {
					t.Errorf("literal changed: got %q, want %q", c.Value, want)
				}
			}
			semantic := AnalyzeQuery(query)
			if len(semantic.Errors) != 0 || len(semantic.Conditions) != 1 || semantic.Conditions[0].Operator != "matches regex" {
				t.Errorf("semantic %q: %#v", query, semantic)
			}
		}
	}
	for _, query := range []string{`T | where Message matches regex`, `T | where Message matches regex and`, `T | where Message matches regex )`} {
		if r := ExtractConditions(query); len(r.Errors) == 0 {
			t.Errorf("accepted missing operand: %s", query)
		}
	}
	for _, rhs := range []string{`"regexPattern"`, `rhsPattern`, `['regexPattern']`} {
		r := ExtractConditions("T | where Message matches " + rhs)
		if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != "matches" {
			t.Errorf("shorthand %s: %#v", rhs, r)
		}
	}
}
