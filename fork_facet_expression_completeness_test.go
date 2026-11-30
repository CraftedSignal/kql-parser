package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Fork and facet-with return separate result tables. Scoped predicates cannot
// be flattened into the Boolean expression for the enclosing query.
// https://learn.microsoft.com/en-us/kusto/query/fork-operator
// https://learn.microsoft.com/en-us/kusto/query/facet-operator
const forkFacetExpressionNote = "boolean-expression: fork or facet branches have scoped filters, so no complete expression can be published"

func TestForkFacetScopedFiltersMakeExpressionIncomplete(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		wantOuter   bool
	}{
		{"fork two branches", `T | where A == 1 | fork (where (B == 2)) (where (C == 3))`, true},
		{"fork filter alias", `T | where A == 1 | fork (filter (B == 2)) (filter (C == 3))`, true},
		{"fork one filter", `T | where A == 1 | fork (where (B == 2)) (take (5))`, true},
		{"fork no outer", `T | fork (where (B == 2)) (where (C == 3))`, false},
		{"fork grouped", `T | where A == 1 | fork (where ((B == 2) or (C == 3))) (where (D == 4))`, true},
		{"fork comments and strings", `T | where A == 1 | fork (where (B == "where (C == 3)" /* comment */)) (where (C == 3))`, true},
		{"facet where", `T | where A == 1 | facet by Category with (where (B == 2))`, true},
		{"facet filter", `T | where A == 1 | facet by Category with (filter (B == 2))`, true},
		{"facet grouped", `T | where A == 1 | facet by Category with (where ((B == 2) or (C == 3)))`, true},
		{"facet nested tabular input", `T | where A == 1 | facet by Category with ((U | where X == 2))`, true},
		{"facet union input", `T | where A == 1 | facet by Category with (union (U | where X == 2), V)`, true},
		{"facet union later input", `T | where A == 1 | facet by Category with (union (U | project Y), (V | where X == 2))`, true},
		{"reachable source alias", `let Q = T; Q | where A == 1 | fork (where (B == 2)) (where (C == 3))`, true},
		{"unused filtered let", `let Q = T | where X == 1; U | where A == 1 | fork (where (B == 2)) (where (C == 3))`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, result := range map[string]*ParseResult{"extract": ExtractConditions(tc.query), "extract context": ExtractConditionsContext(context.Background(), tc.query)} {
				if len(result.Errors) != 0 || !result.ExpressionIncomplete || result.Expression != nil || !containsString(result.Warnings, forkFacetExpressionNote) {
					t.Errorf("%s: expr=%+v incomplete=%t errors=%v warnings=%v", name, result.Expression, result.ExpressionIncomplete, result.Errors, result.Warnings)
				}
				if tc.wantOuter && (len(result.Conditions) == 0 || result.Conditions[0].Field != "A" || len(result.ExpressionFragments) == 0) {
					t.Errorf("%s: conditions=%+v fragments=%+v", name, result.Conditions, result.ExpressionFragments)
				}
				if !tc.wantOuter && len(result.Conditions) != 0 {
					t.Errorf("%s: invented conditions %+v", name, result.Conditions)
				}
				data, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if !decoded.ExpressionIncomplete || decoded.Expression != nil {
					t.Errorf("%s JSON: %s", name, data)
				}
			}
			for name, result := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(tc.query), "analyze context": AnalyzeQueryContext(context.Background(), tc.query)} {
				if len(result.Errors) != 0 || !result.ExpressionIncomplete || result.Expression != nil || !containsString(result.Warnings, forkFacetExpressionNote) {
					t.Errorf("%s: expr=%+v incomplete=%t errors=%v warnings=%v", name, result.Expression, result.ExpressionIncomplete, result.Errors, result.Warnings)
				}
				if tc.wantOuter && (len(result.Conditions) == 0 || result.Conditions[0].Field != "A" || len(result.ExpressionFragments) == 0) {
					t.Errorf("%s: conditions=%+v fragments=%+v", name, result.Conditions, result.ExpressionFragments)
				}
				data, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var decoded SemanticQuery
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if !decoded.ExpressionIncomplete || decoded.Expression != nil {
					t.Errorf("%s JSON: %s", name, data)
				}
			}
		})
	}
}

func TestForkFacetCompletenessControls(t *testing.T) {
	for _, query := range []string{
		`T | where A == 1 | facet by Category`,
		`T | where A == 1 | facet by Category with (project (toscalar(U | where X == 2 | count)))`,
		`T | where A == 1 | fork (project (toscalar(U | where X == 2 | count))) (take (5))`,
		`T | where A == 1 | facet by Category with (project (Y in (U | where X == 2)))`,
		`T | where A == 1 | fork (take (5)) (take (10))`,
		`T | where A == 1 | facet by Category with (take (5))`,
		`T | where A == 1 | extend s="fork (where (B == 2))"`,
		"T | where A == 1 // facet by Category with (where (B == 2))\n",
		`let Q = T | where X == 1 | fork (where (B == 2)) (where (C == 3)); U | where A == 1`,
		`T | where ['fork'] == 1 | facet by Category`,
	} {
		for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query)} {
			if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Expression == nil || containsString(result.Warnings, forkFacetExpressionNote) {
				t.Errorf("%s %q: incomplete=%t errors=%v warnings=%v", name, query, result.ExpressionIncomplete, result.Errors, result.Warnings)
			}
		}
		result := AnalyzeQuery(query)
		if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Expression == nil || containsString(result.Warnings, forkFacetExpressionNote) {
			t.Errorf("analyze %q: incomplete=%t errors=%v warnings=%v", query, result.ExpressionIncomplete, result.Errors, result.Warnings)
		}
	}
}

func TestForkFacetCompletenessHonorsBudgetAndCancellation(t *testing.T) {
	query := `T | where A == 1 | fork (where (B == 2)) (where (C == 3))`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, s := ExtractConditionsContext(ctx, query), AnalyzeQueryContext(ctx, query)
	if len(p.Errors) == 0 || len(p.Conditions) != 0 || p.ExpressionIncomplete {
		t.Errorf("canceled extraction: %+v", p)
	}
	if len(s.Errors) == 0 || len(s.Conditions) != 0 || s.ExpressionIncomplete {
		t.Errorf("canceled analyze: %+v", s)
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	if got := extractConditionsContext(context.Background(), query, limits); !strings.Contains(strings.Join(got.Errors, " "), "work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Errorf("budget extraction: %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !strings.Contains(strings.Join(got.Errors, " "), "work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Errorf("budget analyze: %+v", got)
	}
}

func TestForkFacetGuardPreservesParseWhereDetection(t *testing.T) {
	for _, query := range []string{
		`T | parse-where Text with "x=" Id | fork (where (B == 2)) (take (5))`,
		`T | fork (where (B == 2)) (take (5)) | parse-where Text with "x=" Id`,
	} {
		for name, result := range map[string]*ParseResult{"extract": ExtractConditions(query)} {
			if len(result.Errors) != 0 || !result.ExpressionIncomplete || result.Expression != nil || !containsString(result.Warnings, parseWhereExpressionIncompleteNote) {
				t.Errorf("%s %q: %+v", name, query, result)
			}
		}
		result := AnalyzeQuery(query)
		if len(result.Errors) != 0 || !result.ExpressionIncomplete || result.Expression != nil || !containsString(result.Warnings, parseWhereExpressionIncompleteNote) {
			t.Errorf("analyze %q: %+v", query, result)
		}
	}
}

func TestForkFacetGuardWorkIsLinear(t *testing.T) {
	query := "T " + strings.Repeat("| fork (take (5)) (take (10)) ", 80)
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	stream := preflight(query, budget, false, &errorListener{budget: budget})
	tokens := stream.GetAllTokens()
	budget.work = 0
	parseWhere, branch := scanParseWhereAndForkFacetFilters(tokens, 0, budget)
	if parseWhere || branch {
		t.Fatalf("unfiltered branches classified as filtered")
	}
	if budget.work > 4*len(tokens) {
		t.Fatalf("branch scan used %d work for %d tokens", budget.work, len(tokens))
	}
}
