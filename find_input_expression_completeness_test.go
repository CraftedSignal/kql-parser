package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestFindInputFiltersWithholdCompleteExpression(t *testing.T) {
	for _, query := range []string{
		`find in ((T | where A == 1)) where B == 2`,
		`let FilterA=(T:(A:long)){ T | where A==1 }; find in ((U | invoke FilterA())) where B==2`,
		`let X=U | invoke FilterA(); find in (X) where B==2`,
		`find in ((U | unknown_filter A)) where B==2`,
		`find in ((U | evaluate custom_plugin())) where B==2`,
		`find in ((FilterA())) where B==2`,
		`find in ((database("db").FilterA())) where B==2`,
		`find in ((cluster("c").database("db").FilterA())) where B==2`,
		`let X=database("db").FilterA(); find in (X) where B==2`,
		`find in ((['Filter A']())) where B==2`,
		`let X=FilterA(); find in (X) where B==2`,
		`find in ((T | where A==1), U) where B==2`,
		`find in ((T | where A==1 or C==3), U) where B==2`,
		`find in ((union (T | where A==1), U)) where B==2`,
		`find in ((T | join (U | where A==1) on Key)) where B==2`,
		`let X = T | where A==1; find in (X) where B==2`,
		`let X = U | where A==1; find in ((T | lookup (X) on Key)) where B==2`,
		`let X = U | where A==1; find in ((T | lookup kind=inner (X) on Key)) where B==2`,
		`let X = U | where A==1; let Y = T | lookup (X) on Key; find in (Y) where B==2`,
		`let X = U | where A==1; find in ((T | join kind=inner (X) on Key)) where B==2`,
		`let X = U | where A==1; find in ((T | lookup (V | lookup (X) on Key) on Key)) where B==2`,
		`let ['X Y'] = T | where A==1; find in (['X Y']) where B==2`,
		`let X = T | where A==1; let Y = X; find in (Y) where B==2`,
		`let X = T | where A==1; find in ((union X, U)) where B==2`,
		`let X=U|where A==1; find in ((union kind=inner (X), T)) where B==2`,
		`let X=U|where A==1; find in ((union hint.concurrency=2 hint.spread=1 kind=inner withsource=Src isfuzzy=true X, T)) where B==2`,
		`let X=U|where A==1; find in ((union withsource=['Source Name'] (X), T)) where B==2`,
		`let X=U|where A==1; find in ((union withsource=Src (X), T)) where B==2`,
		`let X=U|where A==1; find in ((union isfuzzy=true X, T)) where B==2`,
		`let X=U|where A==1; find in ((union kind=inner T, (X))) where B==2`,
		`let X=U|where A==1; let Y=T|join X on Key; find in (Y) where B==2`,
		`let X=U|where A==1; let Y=T|join kind=inner X on Key; find in (Y) where B==2`,
		`let X=U|where A==1; let Y=T|lookup kind=leftouter X on Key; find in (Y) where B==2`,
		`let ['X Y']=U|where A==1; let Y=T|join ['X Y'] on Key; find in (Y) where B==2`,
		`let X=U|where A==1; let Y=T|join (X) on Key; find in (Y) where B==2`,
		`let X=U|where A==1; let Y=union kind=inner X, T; find in (Y) where B==2`,
		`let X = T | where A==1; find in ((union (U | project B), X)) where B==2`,
		`let X = T | where A==1; find in ((materialize(X))) where B==2`,
		`let X = T | where A==1; let Y = union X, U; find in (Y) where B==2`,
		`find in ((find in ((T | where A==1)) where C==3), U) where B==2`,
		`let X = find in ((T | where A==1)) where C==3; X | where B==2`,
	} {
		t.Run(query, func(t *testing.T) {
			p := ExtractConditions(query)
			s := AnalyzeQuery(query)
			for _, value := range []any{p, s} {
				encoded, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err = json.Unmarshal(encoded, &restored); err != nil {
					t.Fatal(err)
				}
				if !restored.ExpressionIncomplete || restored.Expression != nil || len(restored.ExpressionFragments) == 0 {
					t.Fatalf("JSON lost incompleteness: %s", encoded)
				}
			}

			pWarnings, sWarnings := p.Warnings, s.Warnings
			if query == `let X = find in ((T | where A==1)) where C==3; X | where B==2` {
				pWarnings = legacyScopedWarnings(t, p, "X")
				sWarnings = legacyScopedWarnings(t, s, "X")
				for _, value := range []any{p, s} {
					body := legacyOwnedBody(t, value, "X")
					if !body.ExpressionIncomplete || body.Expression != nil || !containsConditionField(body.Conditions, "C") || containsConditionField(legacyParseResult(t, value).Conditions, "C") {
						t.Fatalf("find body ownership lost: %+v", body)
					}
				}
			}
			if !p.ExpressionIncomplete || p.Expression != nil || len(p.ExpressionFragments) == 0 || !containsConditionField(p.Conditions, "B") || !containsString(pWarnings, findInputExpressionIncompleteNote) {
				t.Fatalf("extract falsely complete or dropped outer predicate: %+v", p)
			}
			if !s.ExpressionIncomplete || s.Expression != nil || len(s.ExpressionFragments) == 0 || !containsConditionField(s.Conditions, "B") || !containsString(sWarnings, findInputExpressionIncompleteNote) {
				t.Fatalf("analyze falsely complete or dropped outer predicate: %+v", s)
			}
		})
	}
}

func TestFindInputSafeSourcesRemainComplete(t *testing.T) {
	for _, query := range []string{
		`find in (T, U) where B==2`,
		`find in ((((T | project B)))) where B==2`,
		`find in ((union (T | project B), U)) where B==2`,
		`find in ((table("U") | project B)) where B==2`,
		`find in ((database("db").T | project B)) where B==2`,
		`find in ((cluster("c").database("db").T | project B)) where B==2`,
		`find in ((U | project B | extend C=abs(B))) where B==2`,
		`find in ((U | extend C=toscalar(V | invoke FilterA()))) where B==2`,
		`let X=U|invoke FilterA(); find in (T) where B==2`,
		`find in ((U | extend C="| invoke FilterA()")) where B==2`,
		`let X=U|project B; find in ((union kind=inner (X), T)) where B==2`,
		`let X=U|where A==1; find in ((union withsource=Src T, U)) where B==2`,
		`let Src=U|where A==1; find in ((union withsource=Src T, U)) where B==2`,
		`let X=U|project Key; let Y=T|join X on Key; find in (Y) where B==2`,
		`let X=U|project Key; let Y=T|join kind=inner X on Key; find in (Y) where B==2`,
		`let ['X Y']=U|project Key; let Y=T|join ['X Y'] on Key; find in (Y) where B==2`,
		`let X = U | project Key; find in ((T | lookup (X) on Key)) where B==2`,
		`let X = U | project Key; find in ((T | lookup kind=inner (X) on Key)) where B==2`,
		`let X = U | where A==1; let X = V | project Key; find in ((T | lookup (X) on Key)) where B==2`,
		`let X = U | where A==1; find in ((T | lookup (V) on $left.Key == strlen(X))) where B==2`,
		`let X = U | where A==1; find in ((T | project B, V=toscalar(U | lookup (X) on Key | count))) where B==2`,
		`let X = U | where A==1; find in ((T | lookup (V) on Key)) where B==2`,
		`let X = U | where A==1; find in ((T | project B, V=strlen(X))) where B==2`,
		`find in ((T | project B)) where B==2`,
		`find in ((T | extend Message="| where A==1" | project B)) where B==2`,
		"find in ((T | project B /* | where A==1 */)) where B==2",
		`let X = T | where A==1; find in (U) where B==2`,
		`let X = T | project B; find in (X) where B==2`,
		`let Value = U | where A==1; find in ((T | project B, Value)) where B==2`,
		`let Value = U | where A==1; let X = T | project B, Value; find in (X) where B==2`,
		`let Value = U | where A==1; find in ((T | project B, V=strlen(Value))) where B==2`,
		`find in ((T | project B, Value=toscalar(U | where A==1 | count))) where B==2`,
		`let X = T | project B, Value=toscalar(U | where A==1 | count); find in (X) where B==2`,
		`let X = T | where A==1; let X = U; find in (X) where B==2`,
	} {
		t.Run(query, func(t *testing.T) {
			p := ExtractConditions(query)
			s := AnalyzeQuery(query)
			if p.ExpressionIncomplete || p.Expression == nil {
				t.Fatalf("extract incomplete: %+v", p)
			}
			if s.ExpressionIncomplete || s.Expression == nil {
				t.Fatalf("analyze incomplete: %+v", s)
			}
		})
	}
}

func TestFindInputMalformedChildReportsSyntaxDiagnostic(t *testing.T) {
	query := `find in ((T | where A == ), U) where B == 2`
	p := ExtractConditions(query)
	s := AnalyzeQuery(query)
	if !strings.Contains(strings.Join(p.Errors, " "), "mismatched input ')'") || !p.ExpressionIncomplete || p.Expression != nil || !containsConditionField(p.Conditions, "B") || !containsString(p.DataSources, "T") || !containsString(p.DataSources, "U") {
		t.Errorf("extract omitted syntax diagnostic or lost healthy outer result: %+v", p)
	}
	if !strings.Contains(strings.Join(s.Errors, " "), "mismatched input ')'") || !s.ExpressionIncomplete || s.Expression != nil || !containsConditionField(s.Conditions, "B") || !containsString(s.DataSources, "T") || !containsString(s.DataSources, "U") {
		t.Errorf("analyze omitted syntax diagnostic or lost healthy outer result: %+v", s)
	}
}

func containsSyntaxError(errors []string) bool {
	for _, err := range errors {
		if strings.Contains(err, "mismatched input") || strings.Contains(err, "no viable alternative") || strings.Contains(err, "extraneous input") {
			return true
		}
	}
	return false
}

func TestFindInputUnionChildDoesNotReportSyntaxDiagnostic(t *testing.T) {
	query := `find in ((union (T | where A==1), U)) where B==2`
	if p := ExtractConditions(query); len(p.Errors) != 0 {
		t.Fatalf("valid union input reported syntax error: %+v", p)
	}
	if s := AnalyzeQuery(query); len(s.Errors) != 0 {
		t.Fatalf("valid union input reported syntax error: %+v", s)
	}
	malformed := `find in ((union (T | where A==), U)) where B==2`
	if p := ExtractConditions(malformed); !containsSyntaxError(p.Errors) {
		t.Fatalf("malformed union child omitted syntax error: %+v", p)
	}
}

func TestFindInputCancellationAndWorkBudget(t *testing.T) {
	query := `find in ((T | where A==1), U) where B==2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p := ExtractConditionsContext(ctx, query); len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete {
		t.Fatalf("canceled: %+v", p)
	}
	if p := AnalyzeQueryContext(ctx, query); len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete {
		t.Fatalf("canceled: %+v", p)
	}
	limits := defaultParseLimits()
	limits.maxWork = 200
	if p := extractConditionsContext(context.Background(), query, limits); len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete {
		t.Fatalf("limited: %+v", p)
	}
	if p := analyzeQueryContext(context.Background(), query, limits); len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete {
		t.Fatalf("limited: %+v", p)
	}
}

func TestFindInputStrictBudgets(t *testing.T) {
	query := `let X = T | where A==1; find in (X, U) where B==2`
	for _, kind := range []string{"token", "work", "output"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			switch kind {
			case "token":
				limits.maxTokens = 4
			case "work":
				limits.maxWork = 200
			case "output":
				limits.maxOutputItems = 1
			}
			p := extractConditionsContext(context.Background(), query, limits)
			s := analyzeQueryContext(context.Background(), query, limits)
			if len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete || p.Expression != nil || len(p.ExpressionFragments) != 0 {
				t.Fatalf("extraction exposed partial output: %+v", p)
			}
			if len(s.Errors) == 0 || len(s.Conditions) != 0 || s.ExpressionIncomplete || s.Expression != nil || len(s.ExpressionFragments) != 0 {
				t.Fatalf("analysis exposed partial output: %+v", s)
			}
		})
	}
}

func TestFindNormalizerSelectsOuterWhere(t *testing.T) {
	for _, query := range []string{
		`find in ((T | where A == 1)) where B == 2`,
		`find in ((T | extend Message=" where X == 1 " | project B)) where B == 2`,
		`find in (T /* where A == 1 */) where B == 2`,
	} {
		if got := normalizeFindOperator(query); got != `DummyTable | where B == 2` {
			t.Fatalf("normalization chose nested or quoted where: %q", got)
		}
	}
}

func TestFindSourceGuardsDoNotRechargeTokens(t *testing.T) {
	for _, query := range []string{`find in ((T | lookup kind=inner (X) on Key)) where B==2`, `find in ((union kind=inner withsource=Src isfuzzy=true (X), T)) where B==2`} {
		t.Run(query, func(t *testing.T) {
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			bindings := []LetStatement{{Name: "X", Expression: `U | where A==1`}}
			stream := preflight(query, budget, true, &errorListener{budget: budget})
			// Resolving the let has already inventoried its authored tokens.
			preflight(bindings[0].Expression, budget, true, &errorListener{budget: budget})
			tokensBefore, workBefore := budget.tokens, budget.work
			budget.limits.maxTokens = tokensBefore
			if !hasFindInputFilters(stream.GetAllTokens(), 0, bindings, len(bindings), budget) {
				t.Fatal("input alias filter was missed")
			}
			if budget.tokens != tokensBefore || budget.work <= workBefore {
				t.Fatalf("guard must charge work, not duplicate tokens: before=%d/%d after=%d/%d", tokensBefore, workBefore, budget.tokens, budget.work)
			}
		})
	}
}
