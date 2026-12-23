package kql

import (
	"reflect"
	"testing"
)

func TestExpressionPreservesHasAllAsAnd(t *testing.T) {
	result := ExtractConditions(`events | where ProcessCommandLine has_all ("whoami", "/priv")`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if result.Expression.Operator != BooleanAnd {
		t.Fatalf("expected has_all to become AND, got %#v", result.Expression)
	}
	if len(result.Expression.Children) != 2 {
		t.Fatalf("expected two has_all children, got %#v", result.Expression)
	}
}

func TestExpressionPreservesNegatedHasAllAsOr(t *testing.T) {
	result := ExtractConditions(`events | where not(ProcessCommandLine has_all ("whoami", "/priv"))`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if result.Expression.Operator != BooleanOr {
		t.Fatalf("expected negated has_all to become OR, got %#v", result.Expression)
	}
	if len(result.Expression.Children) != 2 {
		t.Fatalf("expected two negated has_all children, got %#v", result.Expression)
	}
	for _, condition := range result.Conditions {
		if !condition.Negated {
			t.Fatalf("expected negated leaves, got %#v", result.Conditions)
		}
	}
}

func TestExpressionPreservesNegatedSameFieldOr(t *testing.T) {
	result := ExtractConditions(`events | where not(ProcessCommandLine contains "whoami") or not(ProcessCommandLine contains "/priv")`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if result.Expression.Operator != BooleanOr || len(result.Expression.Children) != 2 {
		t.Fatalf("expected OR over two negated leaves, got %#v", result.Expression)
	}
	if len(result.Conditions) != 2 {
		t.Fatalf("expected two separate negated conditions, got %#v", result.Conditions)
	}
	for _, condition := range result.Conditions {
		if !condition.Negated || len(condition.Alternatives) != 0 {
			t.Fatalf("negated OR leaves must not merge into alternatives: %#v", result.Conditions)
		}
	}
}

func TestExpressionPreservesHasAnyAlternativesInGroupedLogic(t *testing.T) {
	result := ExtractConditions(`events | where (ProcessCommandLine has_any ("whoami", "hostname") and Image == "cmd.exe") or ParentImage == "winword.exe"`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if len(result.Conditions) != 3 {
		t.Fatalf("expected compacted alternatives plus two scalar conditions, got %#v", result.Conditions)
	}
	if len(result.Conditions[0].Alternatives) != 2 {
		t.Fatalf("expected has_any alternatives to stay compacted, got %#v", result.Conditions[0])
	}
	if result.Expression.Operator != BooleanOr {
		t.Fatalf("expected grouped expression root OR, got %#v", result.Expression)
	}
	if len(result.Expression.Children) != 2 {
		t.Fatalf("expected two OR children, got %#v", result.Expression)
	}
	left := result.Expression.Children[0]
	if left.Operator != BooleanAnd || len(left.Children) != 2 {
		t.Fatalf("expected left OR branch to be AND(has_any, image), got %#v", left)
	}
	requireConditionIndex(t, left.Children[0], 0)
	requireConditionIndex(t, left.Children[1], 1)
	requireConditionIndex(t, result.Expression.Children[1], 2)
}

func TestExpressionPreservesGroupedSameFieldOrAlternatives(t *testing.T) {
	result := ExtractConditions(`events | where CommandLine contains "whoami" and (Image == "cmd.exe" or Image == "powershell.exe") and not(AccountName == "SYSTEM")`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if len(result.Conditions) != 3 {
		t.Fatalf("expected grouped same-field OR plus surrounding predicates, got %#v", result.Conditions)
	}
	if len(result.Conditions[1].Alternatives) != 2 {
		t.Fatalf("expected Image alternatives to stay compacted, got %#v", result.Conditions[1])
	}
	if result.Expression.Operator != BooleanAnd || len(result.Expression.Children) != 3 {
		t.Fatalf("expected AND over command, compacted image alternatives, and negated account, got %#v", result.Expression)
	}
	for index, child := range result.Expression.Children {
		requireConditionIndex(t, child, index)
	}
}

// TestRetainedAzureAutomationPositiveEqualityAlternatives pins a retained
// Azure Monitor query whose positive string equalities combine AND with a
// three-value same-field OR. The expected rows below come from the authored
// Kusto predicate, not from the parser's expression or condition helpers.
// Source: testdata/corpus.json, "Azure Automation jobs that are failed suspended or stopped".
// Operator rules: https://learn.microsoft.com/en-us/kusto/query/logical-operators
func TestRetainedAzureAutomationPositiveEqualityAlternatives(t *testing.T) {
	query := `AzureDiagnostics | where ResourceProvider == "MICROSOFT.AUTOMATION" and Category == "JobLogs" and (ResultType == "Failed" or ResultType == "Stopped" or ResultType == "Suspended")`
	wantFields := []string{"ResourceProvider", "Category", "ResultType"}
	wantAlternatives := [][]string{nil, nil, {"Failed", "Stopped", "Suspended"}}
	wantRHS := []Operand{
		{Kind: OperandString, Source: `"MICROSOFT.AUTOMATION"`, Value: "MICROSOFT.AUTOMATION"},
		{Kind: OperandString, Source: `"JobLogs"`, Value: "JobLogs"},
		{Kind: OperandList, Items: []Operand{
			{Kind: OperandString, Source: `"Failed"`, Value: "Failed"},
			{Kind: OperandString, Source: `"Stopped"`, Value: "Stopped"},
			{Kind: OperandString, Source: `"Suspended"`, Value: "Suspended"},
		}},
	}
	rows := []struct {
		provider, category, result string
		want                       bool
	}{
		{"MICROSOFT.AUTOMATION", "JobLogs", "Failed", true},
		{"MICROSOFT.AUTOMATION", "JobLogs", "Stopped", true},
		{"MICROSOFT.AUTOMATION", "JobLogs", "Suspended", true},
		{"MICROSOFT.AUTOMATION", "JobLogs", "Running", false},
		{"MICROSOFT.OTHER", "JobLogs", "Failed", false},
		{"MICROSOFT.AUTOMATION", "Other", "Failed", false},
	}

	for _, api := range []struct {
		name  string
		parse func(string) ([]Condition, []Condition, BooleanOperator, *QueryDataflow, []string, bool)
	}{
		{"ExtractConditions", func(q string) ([]Condition, []Condition, BooleanOperator, *QueryDataflow, []string, bool) {
			r := ExtractConditions(q)
			if r.Expression == nil {
				return r.Conditions, nil, BooleanOperator("invalid"), r.Dataflow, r.Errors, r.ExpressionIncomplete
			}
			leaves := make([]Condition, 0, len(r.Expression.Children))
			for _, child := range r.Expression.Children {
				if child == nil || child.Operator != BooleanCondition || child.ConditionIndex < 0 || child.ConditionIndex >= len(r.Conditions) {
					return r.Conditions, nil, BooleanOperator("invalid"), r.Dataflow, r.Errors, r.ExpressionIncomplete
				}
				leaves = append(leaves, r.Conditions[child.ConditionIndex])
			}
			return r.Conditions, leaves, r.Expression.Operator, r.Dataflow, r.Errors, r.ExpressionIncomplete
		}},
		{"AnalyzeQuery", func(q string) ([]Condition, []Condition, BooleanOperator, *QueryDataflow, []string, bool) {
			r := AnalyzeQuery(q)
			if r.Expression == nil {
				return r.Conditions, nil, BooleanOperator("invalid"), r.Dataflow, r.Errors, r.ExpressionIncomplete
			}
			leaves := make([]Condition, 0, len(r.Expression.Children))
			for _, child := range r.Expression.Children {
				if child == nil || child.Operator != BooleanCondition || child.Condition == nil {
					return r.Conditions, nil, BooleanOperator("invalid"), r.Dataflow, r.Errors, r.ExpressionIncomplete
				}
				leaves = append(leaves, *child.Condition)
			}
			return r.Conditions, leaves, r.Expression.Operator, r.Dataflow, r.Errors, r.ExpressionIncomplete
		}},
	} {
		t.Run(api.name, func(t *testing.T) {
			conditions, leaves, expressionOperator, dataflow, errors, incomplete := api.parse(query)
			if len(errors) != 0 || incomplete || dataflow == nil || !dataflow.Complete {
				t.Fatalf("errors=%v incomplete=%t dataflow=%#v", errors, incomplete, dataflow)
			}
			if len(conditions) != len(wantFields) || len(leaves) != len(wantFields) || expressionOperator != BooleanAnd {
				t.Fatalf("conditions=%#v leaves=%#v root=%q, want three leaves under AND", conditions, leaves, expressionOperator)
			}
			for i, condition := range conditions {
				if condition.Field != wantFields[i] || condition.Operator != "==" || condition.Negated || !reflect.DeepEqual(condition.Alternatives, wantAlternatives[i]) {
					t.Fatalf("condition[%d]=%#v", i, condition)
				}
				if condition.RHS == nil || !reflect.DeepEqual(*condition.RHS, wantRHS[i]) {
					t.Fatalf("condition[%d] RHS=%#v, want %#v", i, condition.RHS, wantRHS[i])
				}
				if leaves[i].Field != condition.Field || leaves[i].Operator != condition.Operator || leaves[i].Value != condition.Value || leaves[i].Negated || !reflect.DeepEqual(leaves[i].Alternatives, wantAlternatives[i]) || !reflect.DeepEqual(leaves[i].RHS, condition.RHS) {
					t.Fatalf("expression leaf[%d]=%#v, condition=%#v", i, leaves[i], condition)
				}
			}
			for _, row := range rows {
				got := true
				values := map[string]string{
					"ResourceProvider": row.provider,
					"Category":         row.category,
					"ResultType":       row.result,
				}
				for _, condition := range leaves {
					matched := false
					candidates := condition.Alternatives
					if len(candidates) == 0 {
						candidates = []string{condition.Value}
					}
					for _, candidate := range candidates {
						matched = matched || values[condition.Field] == candidate
					}
					got = got && matched
				}
				want := row.want
				if got != want {
					t.Errorf("row provider=%q category=%q result=%q: got %t want %t", row.provider, row.category, row.result, got, want)
				}
			}
		})
	}
}

func TestExpressionPreservesNotBetweenAsOr(t *testing.T) {
	result := ExtractConditions(`events | where Count !between (10 .. 100)`)
	if result.Expression == nil {
		t.Fatalf("expected expression, got nil conditions %#v errors %v", result.Conditions, result.Errors)
	}
	if result.Expression.Operator != BooleanOr {
		t.Fatalf("expected !between to become OR over negated bounds, got %#v", result.Expression)
	}
	if len(result.Expression.Children) != 2 {
		t.Fatalf("expected two !between children, got %#v", result.Expression)
	}
	for _, condition := range result.Conditions {
		if !condition.Negated {
			t.Fatalf("expected !between leaves to be negated, got %#v", result.Conditions)
		}
	}
}

func requireConditionIndex(t *testing.T, expression *ConditionExpression, index int) {
	t.Helper()
	if expression == nil || expression.Operator != BooleanCondition || expression.ConditionIndex != index {
		t.Fatalf("expected condition index %d, got %#v", index, expression)
	}
}

// Alternatives group only within one OR: (a1 or a2) and (b1 or b2) on the
// same field stays two conditions joined by AND.
func TestExpressionKeepsSameFieldOrGroupsSeparateAcrossAnd(t *testing.T) {
	result := ExtractConditions(`events | where (CommandLine contains "a1" or CommandLine contains "a2") and (CommandLine contains "b1" or CommandLine contains "b2")`)
	if len(result.Conditions) != 2 || len(result.Conditions[0].Alternatives) != 2 || len(result.Conditions[1].Alternatives) != 2 {
		t.Fatalf("expected two two-value groups, got %#v", result.Conditions)
	}
	if result.Expression == nil || result.Expression.Operator != BooleanAnd || len(result.Expression.Children) != 2 {
		t.Fatalf("expected AND over the two groups, got %#v", result.Expression)
	}
}
