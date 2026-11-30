package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const parseWhereExpressionNote = "boolean-expression: parse-where can filter rows whose pattern does not match, so no complete expression can be published"

func TestParseWhereMakesWholeQueryExpressionIncomplete(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  []string
	}{
		{"parse-where before explicit filter", `T | parse-where Text with "id=" Id | where X == 1`, []string{"X"}},
		{"explicit filters on both sides", `T | where A == 1 | parse-where Text with "id=" Id | where B == 2`, []string{"A", "B"}},
		{"union branch", `union (T | parse-where Text with "id=" Id), U | where X == 1`, []string{"X"}},
		{"reachable let", `let A = T | parse-where Text with "id=" Id; union A, B | where X == 1`, []string{"X"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, parsed := range map[string]*ParseResult{
				"extract": ExtractConditions(test.query),
				"context": ExtractConditionsContext(context.Background(), test.query),
			} {
				assertParseWhereState(t, name, parsed.Expression != nil, parsed.ExpressionIncomplete, len(parsed.ExpressionFragments), parsed.Conditions, parsed.Warnings, test.want)
				if !containsString(parsed.Warnings, parseWhereExpressionNote) {
					t.Fatalf("%s missing actionable warning: %v", name, parsed.Warnings)
				}
				if test.name != "reachable let" && containsWarningSubstring(parsed.Warnings, "reachable let-scoped filters") {
					t.Fatalf("%s reported a misleading let-scope warning: %v", name, parsed.Warnings)
				}
				encoded, err := json.Marshal(parsed)
				if err != nil {
					t.Fatal(err)
				}
				var restored ParseResult
				if err := json.Unmarshal(encoded, &restored); err != nil {
					t.Fatal(err)
				}
				assertParseWhereState(t, name+" JSON", restored.Expression != nil, restored.ExpressionIncomplete, len(restored.ExpressionFragments), restored.Conditions, restored.Warnings, test.want)
			}
			for name, semantic := range map[string]*SemanticQuery{
				"analyze": AnalyzeQuery(test.query),
				"context": AnalyzeQueryContext(context.Background(), test.query),
			} {
				assertParseWhereState(t, name, semantic.Expression != nil, semantic.ExpressionIncomplete, len(semantic.ExpressionFragments), semantic.Conditions, semantic.Warnings, test.want)
				if !containsString(semantic.Warnings, parseWhereExpressionNote) {
					t.Fatalf("%s missing actionable warning: %v", name, semantic.Warnings)
				}
				encoded, err := json.Marshal(semantic)
				if err != nil {
					t.Fatal(err)
				}
				var restored SemanticQuery
				if err := json.Unmarshal(encoded, &restored); err != nil {
					t.Fatal(err)
				}
				assertParseWhereState(t, name+" JSON", restored.Expression != nil, restored.ExpressionIncomplete, len(restored.ExpressionFragments), restored.Conditions, restored.Warnings, test.want)
			}
		})
	}
}

func containsWarningSubstring(warnings []string, substring string) bool {
	for _, warning := range warnings {
		if strings.Contains(warning, substring) {
			return true
		}
	}
	return false
}

func assertParseWhereState(t *testing.T, name string, hasExpression, incomplete bool, fragmentCount int, conditions []Condition, warnings []string, want []string) {
	t.Helper()
	if hasExpression || !incomplete || fragmentCount == 0 || !containsString(warnings, parseWhereExpressionNote) {
		t.Fatalf("%s should withhold the complete expression and retain fragments: hasExpression=%t incomplete=%t fragments=%d warnings=%v", name, hasExpression, incomplete, fragmentCount, warnings)
	}
	for _, field := range want {
		if !containsConditionField(conditions, field) {
			t.Fatalf("%s dropped explicit condition %q: %+v", name, field, conditions)
		}
	}
}

func TestParseWhereCompletenessScopeAndNonFilteringParse(t *testing.T) {
	controls := []struct {
		name  string
		query string
	}{
		{"plain parse", `T | parse Text with "id=" Id | where X == 1`},
		{"unused let", `let A = T | parse-where Text with "id=" Id; B | where X == 1`},
		{"shadowed let", `let A = T | parse-where Text with "id=" Id; let A = U; A | where X == 1`},
		{"string literal", `T | extend Message = "| parse-where Text with id=" | where X == 1`},
		{"comment", "T // | parse-where Text with id=\n| where X == 1"},
	}
	for _, test := range controls {
		t.Run(test.name, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{"extract": ExtractConditions(test.query), "context": ExtractConditionsContext(context.Background(), test.query)} {
				if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Warnings, parseWhereExpressionNote) {
					t.Fatalf("%s %s should remain expression-complete: %+v", test.name, name, result)
				}
			}
			for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(test.query), "context": AnalyzeQueryContext(context.Background(), test.query)} {
				if result.Expression == nil || result.ExpressionIncomplete || containsString(result.Warnings, parseWhereExpressionNote) {
					t.Fatalf("%s %s should remain expression-complete: %+v", test.name, name, result)
				}
			}
		})
	}
}

func TestParseWhereCompletenessHonorsCancellationAndWorkBudget(t *testing.T) {
	query := `T | parse-where Text with "id=" Id | where X == 1`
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
