package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableFallbackScansReferencedMaterializeLets(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"standalone", `let A=materialize(T | where X == 1); A`},
		{"nested parenthesis", `let A=materialize((T | where X == 1)); A | where Y == 2`},
		{"nested materialize calls", `let A=materialize(materialize(T | where X == 1)); A`},
		{"parenthesized call", `let A=(materialize(T | where X == 1)); A | where Y == 2`},
		{"pipeline after materialize", `let A=materialize(T | where X == 1) | where Y == 2; A`},
		{"join source", `let A=materialize(T | where X == 1); B | join (A) on K`},
		{"union source", `let A=materialize(T | where X == 1); union A, B`},
		{"materialized let chain", `let A=(T | where X == 1 | project K); let C=materialize(A | where Y == 2 | project K); C`},
		{"quoted name and comments", `let ['source A']=materialize(T /* comment */ | where X == "literal // where Fake == 9" /* | where Z == 8 */); ['source A'] | where W == 3`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			owned := tc.name != "union source"
			if owned {
				if result.BindingGraph == nil || len(result.BindingGraph.Invocations) == 0 || len(result.Errors) > 0 || containsConditionField(result.Conditions, "X") || !result.ExpressionIncomplete || result.Expression != nil {
					t.Fatalf("materialize predicate needs an owned body and withheld whole-query formula: %+v", result)
				}
			} else if !containsConditionField(result.Conditions, "X") || !containsString(result.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("unrepresented union input lost conservative candidate/diagnostic: %+v", result)
			}
			candidates := invocationOwnedConditions(result)
			if !containsConditionField(candidates, "X") {
				t.Fatalf("materialize body predicate was omitted: %+v", result)
			}
			if !containsString(result.DataSources, "T") {
				t.Fatalf("materialize tabular source was omitted: %+v", result.DataSources)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var decoded ParseResult
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !containsConditionField(invocationOwnedConditions(&decoded), "X") || owned && (decoded.BindingGraph == nil || decoded.Expression != nil || !decoded.ExpressionIncomplete) {
				t.Fatalf("materialize ownership dropped by JSON: %+v", decoded)
			}
			semantic := AnalyzeQuery(tc.query)
			if owned && (semantic.BindingGraph == nil || semantic.Expression != nil || !semantic.ExpressionIncomplete) || !owned && !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("materialize ownership dropped by AnalyzeQuery: %+v", semantic)
			}
			for _, condition := range candidates {
				if condition.Field == "X" && owned && (condition.StageID == "" || condition.InputScopeID == "") {
					t.Fatalf("materialize body predicate lacks authored ownership: %+v", condition)
				}
				if condition.Field == "X" && !owned && (condition.Pipeline != -1 || condition.StageID != "" || condition.InputScopeID != "") {
					t.Fatalf("unrepresented predicate got invented ownership: %+v", condition)
				}
				if condition.Field == "Fake" || condition.Field == "Z" {
					t.Fatalf("comment/string text fabricated a predicate: %+v", condition)
				}
			}

		})
	}
}

func TestPortableFallbackDoesNotPromoteUnusedMaterializeLets(t *testing.T) {
	query := `let A=materialize(T | where X == 1); B | where Y == 2`
	result := ExtractConditions(query)
	if !containsConditionField(result.Conditions, "Y") || containsConditionField(result.Conditions, "X") {
		t.Fatalf("unused materialize let leaked into root scope: conditions=%+v errors=%v", result.Conditions, result.Errors)
	}
	if containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("unused materialize let caused a false scope warning: %v", result.Errors)
	}
}

func TestMaterializeWrapperScanUsesSharedBudgetAndCancellation(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxWork = 8
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	func() {
		defer func() {
			value := recover()
			abort, ok := value.(budgetAbort)
			if !ok || !strings.Contains(abort.err.Error(), "work budget") {
				t.Fatalf("materialize wrapper scan ignored work budget: %v", value)
			}
		}()
		flattenMaterializeCalls(`materialize(T | where X == 1)`, budget)
	}()

	canceled, stop := newParseBudget(context.Background(), defaultParseLimits())
	stop()
	defer func() {
		if value := recover(); value == nil {
			t.Fatal("materialize wrapper scan ignored cancellation")
		}
	}()
	flattenMaterializeCalls(`materialize(T | where X == 1)`, canceled)
}

func invocationOwnedConditions(result *ParseResult) []Condition {
	if result == nil {
		return nil
	}
	out := append([]Condition(nil), result.Conditions...)
	for _, join := range result.Joins {
		out = append(out, invocationOwnedConditions(join.Subsearch)...)
	}
	if result.BindingGraph != nil {
		for _, inv := range result.BindingGraph.Invocations {
			out = append(out, invocationOwnedConditions(inv.Body)...)
			for _, arg := range inv.Arguments {
				out = append(out, invocationOwnedConditions(arg.Query)...)
			}
		}
	}
	return out
}
