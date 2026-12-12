package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const expectedMvApplyExpressionIncompleteNote = "boolean-expression: mv-apply on-clause filters can remove rows but are not represented, so no complete expression can be published"

func TestMvApplySubqueryFiltersMakeWholeQueryExpressionIncomplete(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"leading where", `T | mv-apply x=Arr on (where x > 1) | where Y == 2`, []string{"Y"}},
		{"leading filter alias", `T | mv-apply x=Arr on (filter x > 1) | where Y == 2`, []string{"Y"}},
		{"comment before filter alias", `T | mv-apply x=Arr on (/* note */ filter x > 1) | where Y == 2`, []string{"Y"}},
		{"wrapped leading filter alias", `T | mv-apply x=Arr on ((filter x > 1)) | where Y == 2`, []string{"Y"}},
		{"outer filters", `T | where A == 1 | mv-apply x=Arr on (where x > 1) | where Y == 2`, []string{"A", "Y"}},
		{"leading search", `T | mv-apply x=Arr on (search "needle") | where Y == 2`, []string{"Y"}},
		{"pipeline where", `T | mv-apply x=Arr on (T | project x | where x > 1) | where Y == 2`, []string{"Y"}},
		{"pipeline filter alias", `T | mv-apply x=Arr on (T | project x | filter x > 1) | where Y == 2`, []string{"Y"}},
		{"union branch filter alias", `T | mv-apply x=Arr on (union (U | filter x > 1), V) | where Y == 2`, []string{"Y"}},
		{"later union branch filter alias", `T | mv-apply x=Arr on (union (U), (V | filter X > 1)) | where Y == 2`, []string{"Y"}},
		{"later union branch where", `T | mv-apply x=Arr on (union (U), (V | where X > 1)) | where Y == 2`, []string{"Y"}},
		{"nested mv-apply filter alias", `T | mv-apply x=Arr on (mv-apply y=x on (filter y > 1)) | where Y == 2`, []string{"Y"}},
		{"nested typed mv-apply filter alias", `T | mv-apply x=Arr on (mv-apply y=x to typeof(long) on (filter y > 1)) | where Y == 2`, []string{"Y"}},
		{"nested typed mv-apply where", `T | mv-apply x=Arr on (mv-apply y=x to typeof(long) on (where y > 1)) | where Y == 2`, []string{"Y"}},
		{"nested function mv-apply filter alias", `T | mv-apply x=Arr on (mv-apply y=pack_array(x) on (filter y > 1)) | where Y == 2`, []string{"Y"}},
		{"nested function mv-apply where", `T | mv-apply x=Arr on (mv-apply y=pack_array(x) on (where y > 1)) | where Y == 2`, []string{"Y"}},
		{"scalar nested mv-apply filter alias", `T | extend z=toscalar(U | mv-apply v=Arr on (filter v > 1) | count) | where Y == 2`, []string{"Y"}},
		{"scalar nested mv-apply where control", `T | extend z=toscalar(U | mv-apply v=Arr on (where v > 1) | count) | where Y == 2`, []string{"Y"}},
		{"nested parse-where", `T | mv-apply x=Arr on (T | parse-where x with "id=" Id) | where Y == 2`, []string{"Y"}},
		{"union branch", `union (T | mv-apply x=Arr on (where x > 1)), U | where Y == 2`, []string{"Y"}},
		{"reachable let", `let A = T | mv-apply x=Arr on (where x > 1); A | where Y == 2`, []string{"Y"}},
		{"reachable let filter alias", `let A = T | mv-apply x=Arr on (filter x > 1); A | where Y == 2`, []string{"Y"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, parsed := range map[string]*ParseResult{
				"extract": ExtractConditions(test.query),
				"context": ExtractConditionsContext(context.Background(), test.query),
			} {
				assertMvApplyIncomplete(t, name, parsed.Expression != nil, parsed.ExpressionIncomplete, len(parsed.ExpressionFragments), parsed.Conditions, legacyMvApplyWarnings(t, parsed, test.name), test.want)
				if containsConditionField(parsed.Conditions, "x") || containsConditionField(parsed.Conditions, "Id") {
					t.Fatalf("%s fabricated a condition from the removed subquery: %+v", name, parsed.Conditions)
				}
				encoded, err := json.Marshal(parsed)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(encoded, &restored); err != nil {
					t.Fatal(err)
				}
				assertMvApplyIncomplete(t, name+" JSON", restored.Expression != nil, restored.ExpressionIncomplete, len(restored.ExpressionFragments), restored.Conditions, legacyMvApplyWarnings(t, restored, test.name), test.want)
			}
			for name, semantic := range map[string]*SemanticQuery{
				"analyze": AnalyzeQuery(test.query),
				"context": AnalyzeQueryContext(context.Background(), test.query),
			} {
				assertMvApplyIncomplete(t, name, semantic.Expression != nil, semantic.ExpressionIncomplete, len(semantic.ExpressionFragments), semantic.Conditions, legacyMvApplyWarnings(t, semantic, test.name), test.want)
				encoded, err := json.Marshal(semantic)
				if err != nil {
					t.Fatal(err)
				}
				var restored SemanticQuery
				if err := json.Unmarshal(encoded, &restored); err != nil {
					t.Fatal(err)
				}
				assertMvApplyIncomplete(t, name+" JSON", restored.Expression != nil, restored.ExpressionIncomplete, len(restored.ExpressionFragments), restored.Conditions, legacyMvApplyWarnings(t, restored, test.name), test.want)
			}
		})
	}
}

func assertMvApplyIncomplete(t *testing.T, name string, hasExpression, incomplete bool, fragments int, conditions []Condition, warnings []string, want []string) {
	t.Helper()
	if hasExpression || !incomplete || fragments == 0 || !containsString(warnings, expectedMvApplyExpressionIncompleteNote) {
		t.Fatalf("%s should withhold the complete expression and retain fragments: hasExpression=%t incomplete=%t fragments=%d warnings=%v", name, hasExpression, incomplete, fragments, warnings)
	}
	for _, field := range want {
		if !containsConditionField(conditions, field) {
			t.Fatalf("%s dropped explicit outer condition %q: %+v", name, field, conditions)
		}
	}
}

func TestMvApplyProjectionAndDecoysRemainExpressionComplete(t *testing.T) {
	for _, query := range []string{
		`T | mv-apply x=Arr on (project x) | where Y == 2`,
		`T | mv-apply x=Arr on (project x | extend s="where x > 1") | where Y == 2`,
		`T | mv-apply x=Arr on (project x | extend s="filter x > 1") | where Y == 2`,
		`T | mv-apply x=Arr on (project filter) | where Y == 2`,
		`T | mv-apply x=Arr on (project (filter)) | where Y == 2`,
		`T | mv-apply x=Arr on (extend z=(filter)) | where Y == 2`,
		`T | mv-apply x=Arr on (project (filter+1)) | where Y == 2`,
		`T | mv-apply x=Arr on (filter | project x) | where Y == 2`,
		`T | mv-apply x=Arr on (union (filter | project x), U) | where Y == 2`,
		`T | mv-apply x=Arr on (extend z=toscalar(U | filter X > 1 | count)) | where Y == 2`,
		`T | mv-apply x=Arr on (extend z=toscalar(U | where X > 1 | count)) | where Y == 2`,
		"T | mv-apply x=Arr on (project x // where x > 1\n) | where Y == 2",
		"T | mv-apply x=Arr on (project x // filter x > 1\n) | where Y == 2",
		`T | extend s="| mv-apply x=Arr on (where x > 1)" | where Y == 2`,
		`let A = T | mv-apply x=Arr on (where x > 1); B | where Y == 2`,
		`let A = T | mv-apply x=Arr on (where x > 1); let A = U; A | where Y == 2`,
	} {
		t.Run(query, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
				if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Warnings, expectedMvApplyExpressionIncompleteNote) {
					t.Fatalf("%s should remain expression-complete: %+v", name, result)
				}
			}
			for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
				if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Warnings, expectedMvApplyExpressionIncompleteNote) {
					t.Fatalf("%s should remain expression-complete: %+v", name, result)
				}
			}
		})
	}
}

func TestMvApplyCompletenessHonorsCancellationAndWorkBudget(t *testing.T) {
	query := `T | mv-apply x=Arr on (filter x > 1) | where Y == 2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || result.ExpressionIncomplete || len(result.Conditions) != 0 {
		t.Fatalf("canceled extraction returned partial output: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || result.ExpressionIncomplete || len(result.Conditions) != 0 {
		t.Fatalf("canceled analysis returned partial output: %+v", result)
	}
	limits := defaultParseLimits()
	limits.maxWork = 200
	if result := extractConditionsContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || result.ExpressionIncomplete || len(result.Conditions) != 0 {
		t.Fatalf("work-limited extraction returned partial output: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || result.ExpressionIncomplete || len(result.Conditions) != 0 {
		t.Fatalf("work-limited analysis returned partial output: %+v", result)
	}
}

func legacyMvApplyWarnings(t *testing.T, value any, name string) []string {
	t.Helper()
	if strings.HasPrefix(name, "reachable let") {
		body := legacyOwnedBody(t, value, "A")
		if body.Dataflow == nil || body.Dataflow.Complete || len(body.MvApplyPredicateScopes) != 1 {
			t.Fatalf("mv-apply body ownership lost: %+v", body)
		}
		return legacyScopedWarnings(t, value, "A")
	}
	return legacyParseResult(t, value).Warnings
}
