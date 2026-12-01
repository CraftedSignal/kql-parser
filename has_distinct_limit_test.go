package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func hasLimitStrings(n int) string {
	values := make([]string, n)
	for i := range values {
		values[i] = fmt.Sprintf("%q", fmt.Sprintf("term%d", i))
	}
	return strings.Join(values, ",")
}

func TestHasAllDistinctLimitPreservesAuthoredPredicate(t *testing.T) {
	values := hasLimitStrings(257)
	for _, predicate := range []string{
		`Message has_all (` + values + `)`,
		`Message has_all (dynamic([` + values + `]))`,
	} {
		for _, prefix := range []string{"", "not("} {
			suffix := ""
			if prefix != "" {
				suffix = ")"
			}
			query := `T | where ` + prefix + predicate + suffix + ` and Flag == true`
			result := ExtractConditions(query)
			leaves := scalarLeaves(result.Expression)
			if len(result.Errors) != 0 || len(result.Conditions) != 1 || len(leaves) != 1 || leaves[0].Text != predicate {
				t.Fatalf("conditions=%d leaves=%+v errors=%q", len(result.Conditions), leaves, result.Errors)
			}
		}
	}
	for _, alias := range []string{"terms", "['terms list']"} {
		predicate := `Message has_all (` + alias + `)`
		query := `let ` + alias + `=dynamic([` + values + `]); T | where ` + predicate
		for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsWithDeclarations(query)} {
			leaves := scalarLeaves(result.Expression)
			if len(result.Errors) != 0 || len(result.Conditions) != 0 || len(leaves) != 1 || leaves[0].Text != predicate {
				t.Fatalf("alias fallback: conditions=%d leaves=%+v errors=%q", len(result.Conditions), leaves, result.Errors)
			}
		}
	}
}

func TestHasAllDistinctLimitAllowsProvenDuplicates(t *testing.T) {
	for _, values := range []string{
		hasLimitStrings(256),
		hasLimitStrings(256) + `,"term0"`,
		hasLimitStrings(256) + `,"\u0074erm0",@"term0"`,
		`dynamic([` + hasLimitStrings(256) + `]),"term0"`,
		strings.TrimSuffix(strings.Repeat(`"same",`, 300), ","),
	} {
		result := ExtractConditions(`T | where Message has_all (` + values + `)`)
		if len(result.Errors) != 0 || len(result.Conditions) == 0 || len(scalarLeaves(result.Expression)) != 0 {
			t.Fatalf("conditions=%d errors=%q", len(result.Conditions), result.Errors)
		}
	}
}

func TestHasAllDistinctLimitConservativeIdentity(t *testing.T) {
	// Case-insensitive matching does not establish how Kusto counts distinct inputs.
	// Non-string coercion likewise must not establish equality between inputs.
	for _, values := range []string{
		hasLimitStrings(256) + `,"TERM0"`,
		hasLimitStrings(255) + `,"\ud800","\ud801"`,
		hasLimitStrings(256) + `,0`,
		strings.TrimSuffix(strings.Repeat(`0,`, 257), ","),
	} {
		result := ExtractConditions(`T | where Message has_all (` + values + `)`)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || len(scalarLeaves(result.Expression)) != 1 {
			t.Fatalf("conditions=%d errors=%q", len(result.Conditions), result.Errors)
		}
	}
}

func TestHasAnyDistinctLimit(t *testing.T) {
	// Test the semantic cap independently of the public token/output allowances.
	for _, n := range []int{10000, 10001} {
		list := kqlExpressionListForTest(t, `dynamic([`+hasLimitStrings(n)+`])`)
		if got := kqlHasListWithinDistinctLimit(list, false, nil); got != (n == 10000) {
			t.Fatalf("%d inputs: eligible=%v", n, got)
		}
	}
	list := kqlExpressionListForTest(t, `dynamic([`+strings.TrimSuffix(strings.Repeat(`"same",`, 10001), ",")+`])`)
	if !kqlHasListWithinDistinctLimit(list, false, nil) {
		t.Fatal("proven duplicates should not consume distinct slots")
	}
}

func TestHasLimitFallbackAPIsAndJSON(t *testing.T) {
	predicate := `Message has_all (` + hasLimitStrings(257) + `)`
	query := `T | where not(` + predicate + `) or Flag == true`
	for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query), ExtractConditionsWithDeclarations(query)} {
		leaves := scalarLeaves(result.Expression)
		if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Expression.Operator != BooleanOr || len(leaves) != 1 || leaves[0].Text != predicate {
			t.Fatalf("parse fallback lost branch: %+v", result)
		}
		encoded, err := json.Marshal(result.Expression)
		if err != nil {
			t.Fatal(err)
		}
		var decoded ConditionExpression
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(result.Expression, &decoded) {
			t.Fatal("expression JSON roundtrip changed fallback")
		}
	}
	for _, result := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query), AnalyzeQueryWithDeclarations(query)} {
		if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Expression.Operator != BooleanOr || result.Expression.Children[0].Scalar == nil || result.Expression.Children[0].Scalar.Text != predicate || !result.Expression.Children[0].Scalar.Negated {
			t.Fatalf("semantic fallback lost branch: %+v", result.Expression)
		}
	}
}

func TestHasLimitScanUsesBudgetAndCancellation(t *testing.T) {
	list := kqlExpressionListForTest(t, `"one", "one"`)
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprint(canceled), func(t *testing.T) {
			limits := defaultParseLimits()
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			reason := "work budget"
			if canceled {
				stop()
				reason = "context canceled"
			} else {
				limits.maxWork = 0
			}
			budget, cancel := newParseBudget(ctx, limits)
			defer cancel()
			defer requireBudgetAbort(t, reason)
			kqlHasListWithinDistinctLimit(list, true, budget)
		})
	}
}

func TestHasAnyOverLimitPreservesScalarWithLargerResourceAllowance(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxInputBytes = 1 << 20
	limits.maxTokens = 50000
	limits.maxWork = 100000000
	limits.maxOutputItems = 100000
	limits.maxMetadataItems = 100000
	predicate := `Message has_any (dynamic([` + hasLimitStrings(10001) + `]))`
	result := extractConditionsContext(context.Background(), `T | where `+predicate, limits)
	leaves := scalarLeaves(result.Expression)
	if len(result.Errors) != 0 || len(result.Conditions) != 0 || len(leaves) != 1 || leaves[0].Text != predicate {
		t.Fatalf("conditions=%d scalars=%d errors=%q", len(result.Conditions), len(leaves), result.Errors)
	}
}
