package kql

import (
	"fmt"
	"testing"
)

// A rename or literal substitution must not let one normalization pass alter
// another pass's data. The expected values come from the authored query, not
// from the normalizers under test.
func TestNormalizationPreservesIndependentIdentifiersAndLiterals(t *testing.T) {
	identifiers := []string{
		"custommake_set", "make_list_suffix", "leftantisemiValue",
		"dematerialize", "UnionEvents", "pattern_extra",
	}
	literals := []string{
		" pattern ", " nodes ", " make_set(B) ",
		" join kind=leftantisemi ", " materialize( ", " union ",
	}
	for _, identifier := range identifiers {
		for _, literal := range literals {
			t.Run(identifier+"/"+literal, func(t *testing.T) {
				quoted := fmt.Sprintf("%q", literal)
				stage := "extend X=" + identifier
				predicate := "where X == " + quoted
				query := "T | " + stage + " | " + predicate
				for _, result := range reservedFieldResults(t, query) {
					if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Expression == nil || len(result.Conditions) != 1 {
						t.Fatalf("query did not produce one complete predicate: %+v", result)
					}
					condition := result.Conditions[0]
					if condition.Field != "X" || condition.SourceField != identifier || condition.Value != literal || condition.RHS == nil || condition.RHS.Source != quoted || condition.RHS.Value != literal {
						t.Fatalf("identifier or literal changed: %+v", condition)
					}
					if result.ComputedExpressions["X"] != identifier || result.Dataflow == nil || !result.Dataflow.Complete || len(result.Dataflow.Bindings) != 1 || result.Dataflow.Bindings[0].Expression != identifier || len(result.Dataflow.Stages) != 2 || result.Dataflow.Stages[0].Source != stage || result.Dataflow.Stages[1].Source != predicate {
						t.Fatalf("binding or authored stages changed: %+v", result)
					}
				}
			})
		}
	}
}
