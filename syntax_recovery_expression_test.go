package kql

import (
	"context"
	"testing"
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
