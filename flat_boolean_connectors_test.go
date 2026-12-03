package kql

import (
	"context"
	"reflect"
	"testing"
)

func TestFlatLogicalOpsMatchEffectiveNegatedConnectors(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantFields []string
		wantOps    []string
		wantRoot   BooleanOperator
	}{
		{
			name:       "not or becomes and",
			query:      `T | where not(A == 1 or B == 2)`,
			wantFields: []string{"A", "B"},
			wantOps:    []string{"AND", "AND"},
			wantRoot:   BooleanAnd,
		},
		{
			name:       "not and becomes or",
			query:      `T | where not(A == 1 and B == 2)`,
			wantFields: []string{"A", "B"},
			wantOps:    []string{"AND", "OR"},
			wantRoot:   BooleanOr,
		},
		{
			name:       "negated group and outer sibling",
			query:      `T | where not(A == 1 and B == 2) or C == 3`,
			wantFields: []string{"A", "B", "C"},
			wantOps:    []string{"AND", "OR", "OR"},
			wantRoot:   BooleanOr,
		},
		{
			name:       "negated nested mixed group",
			query:      `T | where not(A == 1 or (B == 2 and C == 3))`,
			wantFields: []string{"A", "B", "C"},
			wantOps:    []string{"AND", "AND", "OR"},
			wantRoot:   BooleanAnd,
		},
		{
			name:       "negated or group and outer sibling",
			query:      `T | where not(A == 1 or B == 2) and C == 3`,
			wantFields: []string{"A", "B", "C"},
			wantOps:    []string{"AND", "AND", "AND"},
			wantRoot:   BooleanAnd,
		},
		{
			name:       "double negation restores or",
			query:      `T | where not not (A == 1 or B == 2)`,
			wantFields: []string{"A", "B"},
			wantOps:    []string{"AND", "OR"},
			wantRoot:   BooleanOr,
		},
		{
			name:       "mixed same field grouping remains expression driven",
			query:      `T | where A == 1 or A == 2 and A == 3`,
			wantFields: []string{"A", "A", "A"},
			wantOps:    []string{"AND", "OR", "AND"},
			wantRoot:   BooleanOr,
		},
		{
			name:       "negated group across filter stages",
			query:      `T | where not(A == 1 and B == 2) | where C == 3`,
			wantFields: []string{"A", "B", "C"},
			wantOps:    []string{"AND", "OR", "AND"},
			wantRoot:   BooleanAnd,
		},
		{
			name:       "not between expands as or",
			query:      `T | where X !between (1 .. 5)`,
			wantFields: []string{"X", "X"},
			wantOps:    []string{"AND", "OR"},
			wantRoot:   BooleanOr,
		},
		{
			name:       "not between keeps outer and connector",
			query:      `T | where X !between (1 .. 5) and A == 2`,
			wantFields: []string{"X", "X", "A"},
			wantOps:    []string{"AND", "OR", "AND"},
			wantRoot:   BooleanAnd,
		},
	}

	apis := map[string]func(string) ([]Condition, *ConditionExpression, []string){
		"extract": func(query string) ([]Condition, *ConditionExpression, []string) {
			result := ExtractConditions(query)
			return result.Conditions, result.Expression, result.Errors
		},
		"extract context": func(query string) ([]Condition, *ConditionExpression, []string) {
			result := ExtractConditionsContext(context.Background(), query)
			return result.Conditions, result.Expression, result.Errors
		},
		"extract declarations": func(query string) ([]Condition, *ConditionExpression, []string) {
			result := ExtractConditionsWithDeclarations(query)
			return result.Conditions, result.Expression, result.Errors
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for name, parse := range apis {
				conditions, expression, errors := parse(test.query)
				if len(errors) != 0 {
					t.Errorf("%s errors = %v", name, errors)
					continue
				}
				fields := make([]string, len(conditions))
				ops := make([]string, len(conditions))
				for i, condition := range conditions {
					fields[i] = condition.Field
					ops[i] = condition.LogicalOp
				}
				if !reflect.DeepEqual(fields, test.wantFields) {
					t.Errorf("%s fields = %v, want %v", name, fields, test.wantFields)
				}
				if !reflect.DeepEqual(ops, test.wantOps) {
					t.Errorf("%s LogicalOp = %v, want effective flat connectors %v", name, ops, test.wantOps)
				}
				if expression == nil || expression.Operator != test.wantRoot {
					t.Errorf("%s expression root = %+v, want %s", name, expression, test.wantRoot)
				}
			}
			for name, analyze := range map[string]func(string) *SemanticQuery{
				"analyze":              func(query string) *SemanticQuery { return AnalyzeQuery(query) },
				"analyze context":      func(query string) *SemanticQuery { return AnalyzeQueryContext(context.Background(), query) },
				"analyze declarations": func(query string) *SemanticQuery { return AnalyzeQueryWithDeclarations(query) },
			} {
				result := analyze(test.query)
				if len(result.Errors) != 0 {
					t.Errorf("%s errors = %v", name, result.Errors)
					continue
				}
				ops := make([]string, len(result.Conditions))
				fields := make([]string, len(result.Conditions))
				for i, condition := range result.Conditions {
					ops[i] = condition.LogicalOp
					fields[i] = condition.Field
				}
				if !reflect.DeepEqual(fields, test.wantFields) || !reflect.DeepEqual(ops, test.wantOps) {
					t.Errorf("%s fields/logicalops = %v/%v, want %v/%v", name, fields, ops, test.wantFields, test.wantOps)
				}
				if result.Expression == nil || result.Expression.Operator != test.wantRoot {
					t.Errorf("%s expression root = %+v, want %s", name, result.Expression, test.wantRoot)
				}
			}
		})
	}
}

func TestFlatLogicalOpsRemainBestEffortAcrossScalarLeaves(t *testing.T) {
	query := `T | where A == 1 or foo(B) and C == 3`
	for name, parse := range map[string]func(string) *ParseResult{
		"extract":              func(query string) *ParseResult { return ExtractConditions(query) },
		"extract context":      func(query string) *ParseResult { return ExtractConditionsContext(context.Background(), query) },
		"extract declarations": func(query string) *ParseResult { return ExtractConditionsWithDeclarations(query) },
	} {
		result := parse(query)
		if len(result.Errors) != 0 || !containsScalarExpression(result.Expression) {
			t.Errorf("%s did not retain the scalar leaf: errors=%v expression=%+v", name, result.Errors, result.Expression)
			continue
		}
		fields := make([]string, len(result.Conditions))
		ops := make([]string, len(result.Conditions))
		for i, condition := range result.Conditions {
			fields[i] = condition.Field
			ops[i] = condition.LogicalOp
		}
		if !reflect.DeepEqual(fields, []string{"A", "C"}) || !reflect.DeepEqual(ops, []string{"AND", "OR"}) {
			t.Errorf("%s opaque boundary changed flat view: fields/logicalops=%v/%v", name, fields, ops)
		}
	}
}

func TestFlatConnectorSynchronizationRejectsPermutedConditionLeaves(t *testing.T) {
	conditions := []Condition{{LogicalOp: "OR"}, {LogicalOp: "OR"}}
	expression := &ConditionExpression{
		Operator: BooleanAnd,
		Children: []*ConditionExpression{
			{Operator: BooleanCondition, ConditionIndex: 1},
			{Operator: BooleanCondition, ConditionIndex: 0},
		},
	}

	synchronizeFlatConditionConnectors(expression, conditions)

	got := []string{conditions[0].LogicalOp, conditions[1].LogicalOp}
	want := []string{"OR", "OR"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("permuted leaves mutated flat connectors to %v, want unchanged %v", got, want)
	}
}
