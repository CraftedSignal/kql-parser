package kql

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// toscalar evaluates its tabular input before returning a scalar constant.
// Negating a computed scalar outside it cannot negate the input's row filters.
// https://learn.microsoft.com/en-us/kusto/query/toscalar-function
func TestScalarNegationDoesNotEnterTabularFilterScope(t *testing.T) {
	for _, command := range []string{"extend", "project"} {
		for _, predicate := range []string{`B == 1`, `not(B == 1)`, `B == 1 or C == 2`, `not(B == 1 or C == 2)`} {
			scalar := `toscalar(U | where ` + predicate + ` | count) == 1`
			reference := `T | ` + command + ` flag=(` + scalar + `) | where A == 2`
			for _, wrapped := range []string{`not(` + scalar + `)`, `not(not(` + scalar + `))`} {
				query := `T | ` + command + ` flag=` + wrapped + ` | where A == 2`
				for name, parse := range map[string]func(string) *ParseResult{"extract": ExtractConditions, "context": func(q string) *ParseResult { return ExtractConditionsContext(context.Background(), q) }} {
					got, want := parse(query), parse(reference)
					if len(got.Errors)+len(want.Errors) != 0 || !reflect.DeepEqual(got.Conditions, want.Conditions) || !reflect.DeepEqual(got.Expression, want.Expression) {
						t.Errorf("%s %s: got=%+v want=%+v errors=%v/%v", name, query, got.Conditions, want.Conditions, got.Errors, want.Errors)
					}
					for _, condition := range got.Conditions {
						if condition.Field != "A" && condition.Negated != strings.HasPrefix(predicate, "not(") {
							t.Errorf("%s inner negation %s: %+v", name, query, condition)
						}
					}
					if len(got.Conditions) < 2 || got.Conditions[0].Field != "B" || got.Conditions[0].Pipeline == got.Conditions[len(got.Conditions)-1].Pipeline || got.Conditions[len(got.Conditions)-1].Field != "A" || got.Conditions[len(got.Conditions)-1].Negated {
						t.Errorf("%s ownership %s: %+v", name, query, got.Conditions)
					}
				}
				for name, analyze := range map[string]func(string) *SemanticQuery{"analyze": AnalyzeQuery, "context": func(q string) *SemanticQuery { return AnalyzeQueryContext(context.Background(), q) }} {
					got, want := analyze(query), analyze(reference)
					if len(got.Errors)+len(want.Errors) != 0 || !reflect.DeepEqual(got.Conditions, want.Conditions) || !reflect.DeepEqual(got.Expression, want.Expression) {
						t.Errorf("%s %s: got=%+v want=%+v errors=%v/%v", name, query, got.Conditions, want.Conditions, got.Errors, want.Errors)
					}
				}
			}
		}
	}
}
