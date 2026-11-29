package kql

import (
	"context"
	"strings"
	"testing"
)

// Built-in signatures do not permit named arguments. Keep their complete
// source as scalar syntax instead of dropping the argument name and claiming
// a faithful field predicate. This parser does not perform signature binding.
// https://github.com/microsoft/Kusto-Query-Language/blob/master/src/Kusto.Language/Symbols/Signature.cs
func TestNamedFunctionPredicatesStayScalar(t *testing.T) {
	for _, function := range []string{"isnull", "isnotnull", "isempty", "isnotempty"} {
		for _, argument := range []string{`ignored=Column`, `expression = ['Column']`, `['value'] = bag.key`} {
			call := function + "(" + argument + ")"
			for _, form := range []struct {
				predicate, text string
				negated         bool
				conditions      int
			}{
				{call, call, false, 0}, {call + " == false", call + " == false", false, 0},
				{"false != " + call, "false != " + call, false, 0},
				{"not(" + call + ")", call, true, 0},
				{call + " or Marker == 1", call, false, 1},
			} {
				query := "T | where " + form.predicate
				for api, r := range namedPredicateParseAPIs(query) {
					leaves := scalarLeaves(r.Expression)
					if len(r.Errors) != 0 || len(r.Conditions) != form.conditions || len(leaves) != 1 || leaves[0].Text != form.text || leaves[0].Negated != form.negated {
						t.Errorf("%s lost named predicate %s: errors=%v conditions=%+v leaves=%+v", api, query, r.Errors, r.Conditions, leaves)
					}
					if form.conditions == 1 && (r.Conditions[0].Field != "Marker" || r.Expression.Operator != BooleanOr) {
						t.Errorf("%s lost sibling ownership: %+v", api, r)
					}
				}
				for api, r := range namedPredicateSemanticAPIs(query) {
					if len(r.Errors) != 0 || len(r.Conditions) != form.conditions {
						t.Errorf("%s named call became condition %s: %+v", api, query, r)
					}
					var scalar *ScalarPredicate
					if form.conditions == 0 {
						if r.Expression != nil {
							scalar = r.Expression.Scalar
						}
					} else if r.Expression != nil && r.Expression.Operator == BooleanOr && len(r.Expression.Children) == 2 {
						scalar = r.Expression.Children[0].Scalar
					}
					if scalar == nil || scalar.Text != form.text || scalar.Negated != form.negated {
						t.Errorf("%s lost named syntax: %s: %+v", api, query, r.Expression)
					}
				}
			}
		}
	}
}

func TestPositionalFunctionPredicateControls(t *testing.T) {
	for _, function := range []string{"isnull", "isnotnull", "isempty", "isnotempty"} {
		for _, argument := range []string{`Column`, `(['Column'])`, `bag.key`} {
			query := "T | where " + function + "(" + argument + ") == false"
			for api, r := range namedPredicateParseAPIs(query) {
				if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Operator != function || !r.Conditions[0].Negated || r.Expression == nil || r.Expression.Operator != BooleanCondition {
					t.Errorf("%s positional predicate changed %s: %+v", api, query, r)
				}
			}
		}
		for _, argument := range []string{`Column + 1`, `5`, `*`, `Column, Other`, `ignored=Column + 1`} {
			query := "T | where " + function + "(" + argument + ")"
			for api, r := range namedPredicateParseAPIs(query) {
				if len(r.Errors) != 0 || len(r.Conditions) != 0 || len(scalarLeaves(r.Expression)) != 1 {
					t.Errorf("%s opaque control changed %s: %+v", api, query, r)
				}
			}
		}
	}
	// Named arguments remain grammar-supported for calls that require binding.
	query := `let f=(x:long) { x > 0 }; T | where f(x=Column)`
	for api, r := range namedPredicateParseAPIs(query) {
		if len(r.Errors) != 0 || len(r.Conditions) != 0 || len(scalarLeaves(r.Expression)) != 1 || !strings.Contains(scalarLeaves(r.Expression)[0].Text, "f(x=Column)") {
			t.Errorf("%s user function changed: %+v", api, r)
		}
	}
}

func namedPredicateParseAPIs(q string) map[string]*ParseResult {
	return map[string]*ParseResult{"extract": ExtractConditions(q), "extract context": ExtractConditionsContext(context.Background(), q)}
}
func namedPredicateSemanticAPIs(q string) map[string]*SemanticQuery {
	return map[string]*SemanticQuery{"analyze": AnalyzeQuery(q), "analyze context": AnalyzeQueryContext(context.Background(), q)}
}
