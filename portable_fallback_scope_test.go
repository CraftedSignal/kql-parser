package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableFallbackDoesNotPromoteUnusedLetFilters(t *testing.T) {
	query := `let A = (T | where X == 1 | project X); B | extend Z=1 | where Z == 2`

	result := ExtractConditions(query)
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "Z" || !result.Conditions[0].IsComputed {
		t.Fatalf("conditions include out-of-scope let predicate: %+v", result.Conditions)
	}
	if result.Expression == nil || len(scalarLeaves(result.Expression)) != 0 {
		t.Fatalf("expression should retain only the root computed condition: %+v", result.Expression)
	}
	if strings.Contains(strings.Join(result.Errors, " "), portablePredicateExtractionNote) {
		t.Fatalf("unused let predicate should not be reported as a root fallback: %v", result.Errors)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Conditions) != 1 || decoded.Conditions[0].Field != "Z" {
		t.Fatalf("JSON introduced a let predicate: %+v", decoded.Conditions)
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.Conditions) != 1 || semantic.Conditions[0].Field != "Z" || !semantic.Conditions[0].IsComputed {
		t.Fatalf("semantic conditions include out-of-scope let predicate: %+v", semantic.Conditions)
	}
	if semantic.Expression == nil || len(semantic.Expression.Children) != 0 && len(semantic.Expression.Children) != 1 {
		t.Fatalf("semantic expression contains non-root let condition: %+v", semantic.Expression)
	}
	if semantic.Conditions[0].StageID == "" || semantic.Conditions[0].InputScopeID == "" {
		t.Fatalf("root computed condition lost provenance: %+v", semantic.Conditions[0])
	}
}

func TestPortableFallbackKeepsRootJoinUnionAndDynamicListPredicates(t *testing.T) {
	tests := []struct {
		name  string
		query string
		field string
		value string
		scope string
	}{
		{"root filter with dynamic list", `let IOC = dynamic(["a", "b"]); B | where X in (IOC)`, "X", "a", "root"},
		{"join child filter", `let A = (T | where X == 1); B | join (C | where Y == 2) on Id`, "Y", "2", "join"},
		{"union root filter", `let A = (T | where X == 1); union A, B | where Z == 3`, "Z", "3", "root"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			found := false
			conditions := result.Conditions
			if tc.scope == "join" {
				if len(result.Joins) == 0 || result.Joins[0].Subsearch == nil {
					t.Fatalf("join child scope missing: %+v", result.Joins)
				}
				conditions = result.Joins[0].Subsearch.Conditions
			}
			for _, condition := range conditions {
				if condition.Field == tc.field && (condition.Value == tc.value || containsString(condition.Alternatives, tc.value)) {
					found = true
				}
			}
			if !found {
				t.Fatalf("root/join/union predicate was dropped: %+v errors=%v", result.Conditions, result.Errors)
			}
		})
	}
}

func TestPortableFallbackKeepsNestedJoinFiltersOutOfRootExpression(t *testing.T) {
	query := `B | extend Z=1 | where Z == 2 | join (T | where X == 1 | project K) on K`
	result := ExtractConditions(query)
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "Z" || !result.Conditions[0].IsComputed {
		t.Fatalf("nested join predicate leaked into root conditions: %+v", result.Conditions)
	}
	if len(result.Joins) != 1 || result.Joins[0].Subsearch == nil || len(result.Joins[0].Subsearch.Conditions) != 1 || result.Joins[0].Subsearch.Conditions[0].Field != "X" {
		t.Fatalf("nested join predicate lost its child scope: %+v", result.Joins)
	}

	semantic := AnalyzeQuery(query)
	if len(semantic.Conditions) != 1 || semantic.Conditions[0].Field != "Z" || len(semantic.Joins) != 1 || semantic.Joins[0].Subquery == nil || len(semantic.Joins[0].Subquery.Conditions) != 1 || semantic.Joins[0].Subquery.Conditions[0].Field != "X" {
		t.Fatalf("semantic join/root scoping changed: %+v", semantic)
	}
}

func TestPortableFallbackPreservesNativeUnionBranchOwnership(t *testing.T) {
	query := `union (T | where X == 1), (U | where Y == 2) | extend Z=1 | where Z == 3`
	result := ExtractConditions(query)
	if len(result.Conditions) != 3 {
		t.Fatalf("native union predicates changed: %+v", result.Conditions)
	}
	for _, field := range []string{"X", "Y", "Z"} {
		found := false
		for _, condition := range result.Conditions {
			if condition.Field == field && condition.StageID != "" && condition.InputScopeID != "" {
				found = true
			}
		}
		if !found {
			t.Fatalf("union field %s lost native provenance: %+v", field, result.Conditions)
		}
	}
}

func TestReferencedLetFallbackIsUnownedAndDiagnosed(t *testing.T) {
	query := `let A = (T | where X == 1 | project X); A | extend Z=1 | where Z == 2`
	result := ExtractConditions(query)
	if len(result.Conditions) != 2 || result.Conditions[0].Field != "Z" || result.Conditions[1].Field != "X" {
		t.Fatalf("expected root filter plus scoped let candidate: %+v", result.Conditions)
	}
	letPredicate := result.Conditions[1]
	if letPredicate.Pipeline != -1 || letPredicate.StageID != "" || letPredicate.InputScopeID != "" {
		t.Fatalf("let predicate was assigned invented root ownership: %+v", letPredicate)
	}
	if result.Expression == nil || !containsString(result.Errors, portableLetPredicateScopeNote) {
		t.Fatalf("missing scoped uncertainty for let predicate: expression=%+v errors=%v", result.Expression, result.Errors)
	}
	if len(scalarLeaves(result.Expression)) != 0 {
		t.Fatalf("fallback let predicate was fabricated as scalar root expression: %+v", result.Expression)
	}
	if referencedConditionIndexes(result.Expression)[1] {
		t.Fatalf("root expression references unowned let candidate: %+v", result.Expression)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if !containsString(decoded.Errors, portableLetPredicateScopeNote) || decoded.Conditions[1].Pipeline != -1 {
		t.Fatalf("JSON dropped scope uncertainty or unowned marker: %+v", decoded)
	}

	semantic := AnalyzeQuery(query)
	semanticFields := semanticExpressionFields(semantic.Expression)
	if !containsString(semantic.Errors, portableLetPredicateScopeNote) || len(semantic.Conditions) != 2 || !semanticFields["Z"] || semanticFields["X"] {
		t.Fatalf("semantic API did not preserve explicit uncertainty: %+v", semantic)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(canceled, query); len(got.Errors) == 0 {
		t.Fatalf("canceled fallback continued without a diagnostic: %+v", got)
	}
}

func TestPortableLetPredicateScanUsesSharedWorkBudget(t *testing.T) {
	binding := LetStatement{Name: "A", Expression: `T | where X == 1`}
	budget, cancel := newParseBudget(context.Background(), parseLimits{maxWork: 2})
	defer cancel()
	defer func() {
		value := recover()
		abort, ok := value.(budgetAbort)
		if !ok || !strings.Contains(abort.err.Error(), "work budget") {
			t.Fatalf("let predicate scan did not honor shared work budget: %v", value)
		}
	}()
	portableLetPredicates([]LetStatement{binding}, `let A = T | where X == 1; A`, map[string]bool{"a": true}, budget)
}

func semanticExpressionFields(expression *SemanticExpression) map[string]bool {
	fields := make(map[string]bool)
	var visit func(*SemanticExpression)
	visit = func(current *SemanticExpression) {
		if current == nil {
			return
		}
		if current.Condition != nil {
			fields[current.Condition.Field] = true
		}
		for _, child := range current.Children {
			visit(child)
		}
	}
	visit(expression)
	return fields
}

func referencedConditionIndexes(expression *ConditionExpression) map[int]bool {
	indexes := make(map[int]bool)
	var visit func(*ConditionExpression)
	visit = func(current *ConditionExpression) {
		if current == nil {
			return
		}
		if current.Operator == BooleanCondition {
			indexes[current.ConditionIndex] = true
		}
		for _, child := range current.Children {
			visit(child)
		}
	}
	visit(expression)
	return indexes
}
