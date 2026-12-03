package kql

import (
	"context"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestMalformedFilterExpressionRecovery(t *testing.T) {
	for _, query := range []string{`T | where Message == "\q" and EventID == 1`, `T | where a == 1 and (b == )`, `T | where Message == and EventID == 1`, `T | filter a == 1 or (b == )`, `T | where a == 1 and`, `T | where a == | project a`} {
		t.Run(query, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
				if len(result.Errors) == 0 || !result.ExpressionIncomplete || result.Expression != nil {
					t.Errorf("%s published recovered expression: %+v", name, result)
				}
			}
			for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
				if len(result.Errors) == 0 || !result.ExpressionIncomplete || result.Expression != nil {
					t.Errorf("%s published recovered expression: %+v", name, result)
				}
			}
		})
	}
}

func TestFilterRecoveryLaterStageAndValidControls(t *testing.T) {
	for _, query := range []string{`T | where a == 1 and (b == 2 or c == 3)`, `T | where a == 1 | project x =`, `T | where a == 1 | extend x =`} {
		a, b := ExtractConditions(query), AnalyzeQuery(query)
		if a.ExpressionIncomplete || b.ExpressionIncomplete || a.Expression == nil || b.Expression == nil {
			t.Errorf("complete filter lost for %q: %+v %+v", query, a, b)
		}
	}
}

func TestMalformedFilterRecoveryScopesAndLocations(t *testing.T) {
	for _, query := range []string{
		`T | where Message == "é" and (EventID == )`,
		`T | extend x = | where a == 1`,
		`T | join (U | where a == 1 and (b == )) on Key`,
		`T | where Key in (U | where b == )`,
		`search (a == )`,
		`T | where a == 1 and (b ==`,
		`T | where a == 1 or | extend x = 1`,
	} {
		t.Run(query, func(t *testing.T) {
			a, b := ExtractConditions(query), AnalyzeQuery(query)
			if len(a.Errors) == 0 || len(b.Errors) == 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil {
				t.Errorf("recovered predicate claimed complete: %+v %+v", a, b)
			}
		})
	}
}

func TestSyntaxDiagnosticUnknownLocationIsIncomplete(t *testing.T) {
	listener := &errorListener{errors: []string{"unknown diagnostic"}}
	if !syntaxErrorsAffectPredicate(nil, listener, &errorListener{}, nil) {
		t.Fatal("unknown diagnostic source claimed complete")
	}
}

func TestMalformedFilterRecoveryCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a, b := ExtractConditionsContext(ctx, `T | where a ==`), AnalyzeQueryContext(ctx, `T | where a ==`)
	if len(a.Errors) == 0 || len(b.Errors) == 0 {
		t.Fatal("cancellation was lost")
	}
}

func TestMalformedFilterRetainsBestEffortConditions(t *testing.T) {
	query := `T | where Message == "\q" and EventID == 1`
	a, b := ExtractConditions(query), AnalyzeQuery(query)
	if len(a.Conditions) == 0 || len(b.Conditions) == 0 {
		t.Fatal("best-effort conditions lost")
	}
}

func TestMalformedOuterFilterAfterNestedNonFilter(t *testing.T) {
	for _, query := range []string{
		`T | where a == toscalar(U | project x=1) and b ==`,
		`T | where a == 1 | project x = 1 @ | where b == 2`,
		`T | where a == toscalar(U | take 1) and b ==`,
		`T | where a in (U | project a) and b ==`,
		`T | where a == toscalar(U | project x=1) and b == "\q"`,
		"T | where a == toscalar(U | take 1) and b == \"x\" §",
	} {
		t.Run(query, func(t *testing.T) {
			a, b := ExtractConditions(query), AnalyzeQuery(query)
			if len(a.Errors) == 0 || len(b.Errors) == 0 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil {
				t.Errorf("outer recovery claimed complete: %+v %+v", a, b)
			}
		})
	}
}

func TestLexerDiagnosticRespectsNestedPredicateScopes(t *testing.T) {
	for _, tc := range []struct {
		query      string
		incomplete bool
	}{
		{`T | where a == toscalar(U | project x=1) and b == "é"`, true},
		{`T | where a == toscalar(U | take 1) and b == 1`, true},
		{`T | where a == toscalar(U | project x=1`, true},
		{`T | where a == dynamic({"x":[1]}) and b == 1`, true},
		{`T | where a == 1 | project x = toscalar(U | take 1)`, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			lexer := NewKQLLexer(antlr.NewInputStream(tc.query))
			tokens := antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel)
			tokens.Fill()
			listener := &errorListener{budget: budget}
			listener.SyntaxError(lexer, nil, 1, len([]rune(tc.query)), "synthetic lexer diagnostic", nil)
			if got := syntaxErrorsAffectPredicate(tokens.GetAllTokens(), listener, &errorListener{}, budget); got != tc.incomplete {
				t.Errorf("incomplete=%v, want %v", got, tc.incomplete)
			}
		})
	}
}

func TestSyntaxDiagnosticCapturesBaseParserPredicateAncestry(t *testing.T) {
	parser := NewKQLParser(nil)
	parser.SetParserRuleContext(NewWhereOperatorContext(parser, nil, -1))
	listener := &errorListener{}
	listener.SyntaxError(parser.BaseParser, nil, 1, 1, "predicate syntax", nil)
	if len(listener.diagnostics) != 1 || !listener.diagnostics[0].predicate {
		t.Fatal("BaseParser predicate ancestry was lost")
	}
}
