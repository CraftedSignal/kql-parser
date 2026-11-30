package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestUnionBranchFiltersDoNotClaimACompleteBooleanExpression(t *testing.T) {
	tests := []struct {
		name          string
		query         string
		wantFields    []string
		wantSources   []string
		wantPipelines []int
		wantFragments int
		wantOperators []BooleanOperator
	}{
		{
			name:          "mutually exclusive same-field branches",
			query:         `union (T1 | where EventID == 1), (T2 | where EventID == 2)`,
			wantFields:    []string{"EventID", "EventID"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{1, 2},
			wantFragments: 2,
			wantOperators: []BooleanOperator{BooleanCondition, BooleanCondition},
		},
		{
			name:          "branch-local conjunctions",
			query:         `union (T1 | where EventID == 1 and A == 1), (T2 | where EventID == 2 and B == 2)`,
			wantFields:    []string{"EventID", "A", "EventID", "B"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{1, 1, 2, 2},
			wantFragments: 2,
			wantOperators: []BooleanOperator{BooleanAnd, BooleanAnd},
		},
		{
			name:          "branch-local disjunctions",
			query:         `union (T1 | where A == 1 or B == 1), (T2 | where C == 2 or D == 2)`,
			wantFields:    []string{"A", "B", "C", "D"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{1, 1, 2, 2},
			wantFragments: 2,
			wantOperators: []BooleanOperator{BooleanOr, BooleanOr},
		},
		{
			name:          "branch and downstream filters",
			query:         `union (T1 | where EventID == 1), (T2 | where EventID == 2) | where Z == 3`,
			wantFields:    []string{"EventID", "EventID", "Z"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{1, 2, 0},
			wantFragments: 3,
			wantOperators: []BooleanOperator{BooleanCondition, BooleanCondition, BooleanCondition},
		},
		{
			name:          "pipe-form union",
			query:         `T1 | where EventID == 1 | union (T2 | where EventID == 2)`,
			wantFields:    []string{"EventID", "EventID"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{0, 1},
			wantFragments: 2,
			wantOperators: []BooleanOperator{BooleanCondition, BooleanCondition},
		},
		{
			name:          "pipe-form union with only a filtered left input",
			query:         `T1 | where EventID == 1 | union T2`,
			wantFields:    []string{"EventID"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{0},
			wantFragments: 1,
			wantOperators: []BooleanOperator{BooleanCondition},
		},
		{
			name:          "unfiltered leg",
			query:         `union (T1 | where EventID == 1), T2`,
			wantFields:    []string{"EventID"},
			wantSources:   []string{"T1", "T2"},
			wantPipelines: []int{1},
			wantFragments: 1,
			wantOperators: []BooleanOperator{BooleanCondition},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if len(parsed.Errors) != 0 {
				t.Fatalf("ExtractConditions errors = %v", parsed.Errors)
			}
			assertUnionExpressionIncomplete(t, parsed.ExpressionIncomplete, parsed.Expression != nil, parsed.Warnings)
			if len(parsed.ExpressionFragments) != test.wantFragments {
				t.Fatalf("ExtractConditions fragments = %d, want %d", len(parsed.ExpressionFragments), test.wantFragments)
			}
			for index, fragment := range parsed.ExpressionFragments {
				if fragment.Operator != test.wantOperators[index] {
					t.Fatalf("ExtractConditions fragment %d operator = %q, want %q", index, fragment.Operator, test.wantOperators[index])
				}
			}
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("ExtractConditions fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(parsed.Conditions); !reflect.DeepEqual(got, test.wantPipelines) {
				t.Fatalf("ExtractConditions pipelines = %v, want %v", got, test.wantPipelines)
			}
			if !reflect.DeepEqual(parsed.DataSources, test.wantSources) {
				t.Fatalf("ExtractConditions sources = %q, want %q", parsed.DataSources, test.wantSources)
			}

			semantic := AnalyzeQuery(test.query)
			if len(semantic.Errors) != 0 {
				t.Fatalf("AnalyzeQuery errors = %v", semantic.Errors)
			}
			assertUnionExpressionIncomplete(t, semantic.ExpressionIncomplete, semantic.Expression != nil, semantic.Warnings)
			if len(semantic.ExpressionFragments) != test.wantFragments {
				t.Fatalf("AnalyzeQuery fragments = %d, want %d", len(semantic.ExpressionFragments), test.wantFragments)
			}
			for index, fragment := range semantic.ExpressionFragments {
				if fragment == nil || fragment.Operator != test.wantOperators[index] {
					t.Fatalf("AnalyzeQuery fragment %d = %#v, want operator %q", index, fragment, test.wantOperators[index])
				}
			}
			if got := conditionFields(semantic.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("AnalyzeQuery fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(semantic.Conditions); !reflect.DeepEqual(got, test.wantPipelines) {
				t.Fatalf("AnalyzeQuery pipelines = %v, want %v", got, test.wantPipelines)
			}
			if !reflect.DeepEqual(semantic.DataSources, test.wantSources) {
				t.Fatalf("AnalyzeQuery sources = %q, want %q", semantic.DataSources, test.wantSources)
			}

			raw, err := json.Marshal(semantic)
			if err != nil {
				t.Fatalf("marshal semantic query: %v", err)
			}
			var restored SemanticQuery
			if err := json.Unmarshal(raw, &restored); err != nil {
				t.Fatalf("unmarshal semantic query: %v", err)
			}
			if !restored.ExpressionIncomplete || restored.Expression != nil || len(restored.ExpressionFragments) != test.wantFragments || !reflect.DeepEqual(conditionFields(restored.Conditions), test.wantFields) {
				t.Fatalf("JSON roundtrip lost incomplete-expression state or conditions: %+v", restored)
			}
			parseJSON, err := json.Marshal(parsed)
			if err != nil {
				t.Fatalf("marshal parse result: %v", err)
			}
			var restoredParse ParseResult
			if err := json.Unmarshal(parseJSON, &restoredParse); err != nil {
				t.Fatalf("unmarshal parse result: %v", err)
			}
			if !restoredParse.ExpressionIncomplete || restoredParse.Expression != nil || len(restoredParse.ExpressionFragments) != test.wantFragments || !reflect.DeepEqual(conditionFields(restoredParse.Conditions), test.wantFields) {
				t.Fatalf("ParseResult JSON roundtrip lost incomplete-expression state or conditions: %+v", restoredParse)
			}
		})
	}
}

func TestUnionIncompleteFragmentsRetainSearchAndScalarPredicates(t *testing.T) {
	query := `union (T1 | where Account in ((AuditLogs | project Account))), (T2 | search "needle")`
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || !parsed.ExpressionIncomplete || parsed.Expression != nil || len(parsed.ExpressionFragments) != 2 {
		t.Fatalf("ExtractConditions did not preserve incomplete fragments: %+v", parsed)
	}
	if parsed.ExpressionFragments[0].Operator != BooleanScalar || parsed.ExpressionFragments[0].Scalar == nil || parsed.ExpressionFragments[1].Operator != BooleanSearch || parsed.ExpressionFragments[1].Search == nil {
		t.Fatalf("ExtractConditions lost scalar/search predicates: %#v", parsed.ExpressionFragments)
	}
	semantic := AnalyzeQuery(query)
	if len(semantic.Errors) != 0 || !semantic.ExpressionIncomplete || semantic.Expression != nil || len(semantic.ExpressionFragments) != 2 {
		t.Fatalf("AnalyzeQuery did not preserve incomplete fragments: %+v", semantic)
	}
	if semantic.ExpressionFragments[0].Scalar == nil || semantic.ExpressionFragments[1].Search == nil {
		t.Fatalf("AnalyzeQuery lost scalar/search predicates: %#v", semantic.ExpressionFragments)
	}
}

func TestUnionWithoutBranchFiltersKeepsCompleteDownstreamExpression(t *testing.T) {
	for _, query := range []string{
		`union T1, T2 | where EventID == 1`,
		`T1 | where EventID == 1 or EventID == 2`,
	} {
		t.Run(query, func(t *testing.T) {
			parsed := ExtractConditions(query)
			if len(parsed.Errors) != 0 || parsed.ExpressionIncomplete || parsed.Expression == nil {
				t.Fatalf("ExtractConditions should retain the complete expression: %+v", parsed)
			}
			semantic := AnalyzeQuery(query)
			if len(semantic.Errors) != 0 || semantic.ExpressionIncomplete || semantic.Expression == nil {
				t.Fatalf("AnalyzeQuery should retain the complete expression: %+v", semantic)
			}
		})
	}
}

func TestUnionIgnoresFiltersOwnedByJoinSubqueries(t *testing.T) {
	for _, test := range []struct {
		query          string
		wantField      string
		wantExpr       bool
		wantIncomplete bool
	}{
		{query: `T | join (union (U | where A == 1), V) on Id`},
		{query: `T | join (union (U | where A == 1), V) on Id | where B == 2`, wantField: "B", wantExpr: true},
		{query: `T | lookup (union (U | where A == 1), V) on Id`},
		{query: `T | lookup (union (U | where A == 1), V) on Id | where B == 2`, wantField: "B", wantExpr: true},
	} {
		t.Run(test.query, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if len(parsed.Errors) != 0 || parsed.ExpressionIncomplete != test.wantIncomplete || (parsed.Expression != nil) != test.wantExpr {
				t.Fatalf("ExtractConditions attributed nested union to root: %+v", parsed)
			}
			if got := conditionFields(parsed.Conditions); test.wantField == "" && len(got) != 0 || test.wantField != "" && !reflect.DeepEqual(got, []string{test.wantField}) {
				t.Fatalf("ExtractConditions fields = %q; want %q", got, test.wantField)
			}
			semantic := AnalyzeQuery(test.query)
			if len(semantic.Errors) != 0 || semantic.ExpressionIncomplete != test.wantIncomplete || (semantic.Expression != nil) != test.wantExpr {
				t.Fatalf("AnalyzeQuery attributed nested union to root: %+v", semantic)
			}
			if got := conditionFields(semantic.Conditions); test.wantField == "" && len(got) != 0 || test.wantField != "" && !reflect.DeepEqual(got, []string{test.wantField}) {
				t.Fatalf("AnalyzeQuery fields = %q; want %q", got, test.wantField)
			}
		})
	}
}

func TestSemanticExtractionDoesNotInventAndForIncompleteExpression(t *testing.T) {
	semantic := semanticFromExtraction(&ParseResult{
		ExpressionIncomplete: true,
		Conditions: []Condition{
			{Field: "A", Operator: "==", Value: "1"},
			{Field: "B", Operator: "==", Value: "2"},
		},
	}, nil)
	if semantic == nil || !semantic.ExpressionIncomplete || semantic.Expression != nil || len(semantic.Conditions) != 2 {
		t.Fatalf("semantic conversion invented or lost an expression: %+v", semantic)
	}
}

func TestUnionIncompleteExpressionHonorsCancellationAndWorkBudget(t *testing.T) {
	query := `union (T1 | where EventID == 1), (T2 | where EventID == 2)`

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled extraction returned partial output: %+v", got)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled semantic analysis returned partial output: %+v", got)
	}

	limits := defaultParseLimits()
	limits.maxWork = 100
	if got := extractConditionsContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited extraction returned partial output: %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited semantic analysis returned partial output: %+v", got)
	}
}

func assertUnionExpressionIncomplete(t *testing.T, incomplete, hasExpression bool, warnings []string) {
	t.Helper()
	if !incomplete || hasExpression {
		t.Fatalf("union branch expression state = incomplete:%t has-expression:%t; want incomplete and no expression", incomplete, hasExpression)
	}
	for _, warning := range warnings {
		if strings.HasPrefix(warning, "boolean-expression:") {
			return
		}
	}
	t.Fatalf("warnings = %q; want boolean-expression diagnostic", warnings)
}

func conditionFields(conditions []Condition) []string {
	fields := make([]string, len(conditions))
	for i, condition := range conditions {
		fields[i] = condition.Field
	}
	return fields
}

func conditionPipelines(conditions []Condition) []int {
	pipelines := make([]int, len(conditions))
	for i, condition := range conditions {
		pipelines[i] = condition.Pipeline
	}
	return pipelines
}
