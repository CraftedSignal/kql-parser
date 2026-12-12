package kql

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestReachableLetFilterScansDoNotDoubleChargeTokens(t *testing.T) {
	query := nearTokenLimitReachableLetQuery(200)
	limits := defaultParseLimits()
	parsed := extractConditionsContext(context.Background(), query, limits)
	if containsParserBudgetError(parsed.Errors) || len(parsed.Conditions) == 0 {
		t.Fatalf("reachable let below token limit should parse: errors=%v condition_count=%d", parsed.Errors, len(parsed.Conditions))
	}
	semantic := analyzeQueryContext(context.Background(), query, limits)
	if containsParserBudgetError(semantic.Errors) || len(semantic.Conditions) == 0 {
		t.Fatalf("analysis should preserve reachable let below token limit: errors=%v condition_count=%d", semantic.Errors, len(semantic.Conditions))
	}
}

func TestReachableLetFilterScansStillHonorBudgets(t *testing.T) {
	query := nearTokenLimitReachableLetQuery(200)
	t.Run("canonical tokens avoid duplicate scans", func(t *testing.T) {
		limits := defaultParseLimits()
		limits.maxTokens = 1000
		for _, result := range []*ParseResult{extractConditionsContext(context.Background(), query, limits), legacyParseResult(t, analyzeQueryContext(context.Background(), query, limits))} {
			if len(result.Errors) != 0 || result.BindingGraph == nil || len(result.BindingGraph.Invocations) != 1 || len(result.Conditions) != 1 || result.Conditions[0].Field != "Z" {
				t.Fatalf("canonical token reuse lost reachable ownership: %+v", result)
			}
			body := result.BindingGraph.Invocations[0].Body
			if body == nil || len(body.Conditions) != 200 || body.Expression == nil || body.ExpressionIncomplete {
				t.Fatalf("token reuse dropped owned predicates: %+v", body)
			}
		}
	})
	t.Run("token limit", func(t *testing.T) {
		// Canonical declaration tokens replace the old independent legacy
		// re-lex. Two reached evaluations each emit an 802-token body; the
		// selected root and join child emit 14 tokens, sharing a 1618 allowance.
		repeated := strings.Replace(query, "; A | where Z == 1", "; A|join (A) on K|where Z==1", 1)
		for _, allowance := range []int{1618, 1617} {
			limits := defaultParseLimits()
			limits.maxTokens = allowance
			parsed := extractConditionsContext(context.Background(), repeated, limits)
			semantic := analyzeQueryContext(context.Background(), repeated, limits)
			if allowance == 1618 {
				if len(parsed.Errors) != 0 || parsed.BindingGraph == nil || len(parsed.BindingGraph.Invocations) != 2 || len(parsed.Conditions) != 1 || len(semantic.Errors) != 0 || semantic.BindingGraph == nil || len(semantic.BindingGraph.Invocations) != 2 || len(semantic.Conditions) != 1 {
					t.Fatalf("exact reached-child token allowance rejected: parse=%+v semantic=%+v", parsed, semantic)
				}
			} else if len(parsed.Errors) == 0 || !strings.Contains(parsed.Errors[0], "token count") || len(parsed.Conditions) != 0 || parsed.Dataflow != nil || parsed.BindingGraph != nil || len(semantic.Errors) == 0 || !strings.Contains(semantic.Errors[0], "token count") || len(semantic.Conditions) != 0 || semantic.Dataflow != nil || semantic.BindingGraph != nil {
				t.Fatalf("one-less reached-child allowance escaped: parse=%+v semantic=%+v", parsed, semantic)
			}
		}
	})
	t.Run("work limit", func(t *testing.T) {
		limits := defaultParseLimits()
		limits.maxWork = 1000
		parsed := extractConditionsContext(context.Background(), query, limits)
		if len(parsed.Errors) == 0 || !strings.Contains(parsed.Errors[0], "work budget") || len(parsed.Conditions) != 0 {
			t.Fatalf("repeated let scans escaped cooperative work limit: %+v", parsed)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		parsed := ExtractConditionsContext(ctx, query)
		if len(parsed.Errors) == 0 || !strings.Contains(parsed.Errors[0], "context canceled") || len(parsed.Conditions) != 0 {
			t.Fatalf("canceled let scan returned partial output: %+v", parsed)
		}
	})
}

func TestReachableLetFilterScansKeepTransitiveHiddenFilterSemantics(t *testing.T) {
	queries := []struct {
		name  string
		query string
	}{
		{"parse-where through a let alias", `let A = T | parse-where Text with "id=" Id; let B = A; B | where X == 1`},
		{"mv-apply through a let alias and union", `let A = T | mv-apply x=Arr on (where x > 1); let B = A; union B, U | where Y == 2`},
	}
	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if parsed.Expression != nil || !parsed.ExpressionIncomplete || len(parsed.ExpressionFragments) == 0 {
				t.Fatalf("reachable transitive let filter was not retained as incomplete: %+v", parsed)
			}
			semantic := AnalyzeQuery(test.query)
			if semantic.Expression != nil || !semantic.ExpressionIncomplete || len(semantic.ExpressionFragments) == 0 {
				t.Fatalf("analysis lost transitive let filter incompleteness: %+v", semantic)
			}
		})
	}
}

func nearTokenLimitReachableLetQuery(predicateCount int) string {
	predicates := make([]string, predicateCount)
	for i := range predicates {
		predicates[i] = fmt.Sprintf("F%d == 1", i)
	}
	return "let A = T | where " + strings.Join(predicates, " or ") + "; A | where Z == 1"
}

func containsParserBudgetError(errors []string) bool {
	for _, message := range errors {
		if strings.Contains(message, "parser limit exceeded:") {
			return true
		}
	}
	return false
}
