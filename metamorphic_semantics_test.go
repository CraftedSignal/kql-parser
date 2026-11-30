package kql

import (
	"reflect"
	"testing"
)

type semanticConditionFingerprint struct {
	// These root filter ownership IDs remain stable even when an unrelated let
	// adds a source, and comparing them catches accidental scope reassignment.
	StageID        string
	InputScopeID   string
	FieldBinding   *FieldBindingRef
	Field          string
	Operator       string
	Value          string
	RHS            *Operand
	ValueReference string
	Negated        bool
	PipeStage      int
	LogicalOp      string
	Alternatives   []string
	IsComputed     bool
	SourceField    string
	Pipeline       int
}

type semanticExpressionFingerprint struct {
	Operator  BooleanOperator
	Condition *semanticConditionFingerprint
	Scalar    *ScalarPredicate
	Search    *SearchPredicate
	Children  []semanticExpressionFingerprint
}

type querySemanticFingerprint struct {
	Conditions           []semanticConditionFingerprint
	Warnings             []string
	Expression           *semanticExpressionFingerprint
	Fragments            []semanticExpressionFingerprint
	ExpressionIncomplete bool
}

// Source inventory is intentionally excluded: the unused-let case adds its
// authored source without changing root predicate semantics.
func TestEquivalentRootPredicateSpellingsKeepSemanticFingerprint(t *testing.T) {
	base := `Events | where A == 1 and (B == "x" or C != 3)`
	variants := []struct {
		name  string
		query string
	}{
		{"redundant predicate parentheses", `Events | where ((A == 1) and ((B == "x") or (C != 3)))`},
		{"comments and whitespace", "Events // source comment\n |  where\n A == 1 and (B == \"x\" or C != 3) // predicate comment\n"},
		{"unused let", `let Spare = UnusedTable; Events | where A == 1 and (B == "x" or C != 3)`},
	}

	for _, variant := range variants {
		t.Run(variant.name, func(t *testing.T) {
			baseExtract := ExtractConditions(base)
			variantExtract := ExtractConditions(variant.query)
			if len(baseExtract.Errors) != 0 || len(variantExtract.Errors) != 0 {
				t.Fatalf("unexpected extraction errors: base=%v variant=%v", baseExtract.Errors, variantExtract.Errors)
			}
			if baseExtract.Expression == nil || variantExtract.Expression == nil || baseExtract.ExpressionIncomplete || variantExtract.ExpressionIncomplete {
				t.Fatalf("root predicates should remain complete: base=%+v variant=%+v", baseExtract, variantExtract)
			}
			if len(baseExtract.Warnings) != 0 || len(variantExtract.Warnings) != 0 {
				t.Fatalf("equivalent root predicates should not add warnings: base=%v variant=%v", baseExtract.Warnings, variantExtract.Warnings)
			}
			if got, want := fingerprintParseResult(variantExtract), fingerprintParseResult(baseExtract); !reflect.DeepEqual(got, want) {
				t.Fatalf("ExtractConditions semantic fingerprint changed\nbase:    %#v\nvariant: %#v", want, got)
			}

			baseAnalyze := AnalyzeQuery(base)
			variantAnalyze := AnalyzeQuery(variant.query)
			if len(baseAnalyze.Errors) != 0 || len(variantAnalyze.Errors) != 0 {
				t.Fatalf("unexpected analysis errors: base=%v variant=%v", baseAnalyze.Errors, variantAnalyze.Errors)
			}
			if baseAnalyze.Expression == nil || variantAnalyze.Expression == nil || baseAnalyze.ExpressionIncomplete || variantAnalyze.ExpressionIncomplete {
				t.Fatalf("analyzed root predicates should remain complete: base=%+v variant=%+v", baseAnalyze, variantAnalyze)
			}
			if len(baseAnalyze.Warnings) != 0 || len(variantAnalyze.Warnings) != 0 {
				t.Fatalf("equivalent analyzed predicates should not add warnings: base=%v variant=%v", baseAnalyze.Warnings, variantAnalyze.Warnings)
			}
			if got, want := fingerprintSemanticQuery(variantAnalyze), fingerprintSemanticQuery(baseAnalyze); !reflect.DeepEqual(got, want) {
				t.Fatalf("AnalyzeQuery semantic fingerprint changed\nbase:    %#v\nvariant: %#v", want, got)
			}
		})
	}
}

func fingerprintParseResult(result *ParseResult) querySemanticFingerprint {
	conditions := make([]semanticConditionFingerprint, len(result.Conditions))
	for i := range result.Conditions {
		conditions[i] = fingerprintCondition(result.Conditions[i])
	}
	fragments := make([]semanticExpressionFingerprint, len(result.ExpressionFragments))
	for i, fragment := range result.ExpressionFragments {
		fragments[i] = fingerprintConditionExpression(fragment, result.Conditions)
	}
	var expression *semanticExpressionFingerprint
	if result.Expression != nil {
		fingerprint := fingerprintConditionExpression(result.Expression, result.Conditions)
		expression = &fingerprint
	}
	return querySemanticFingerprint{
		Conditions: conditions, Warnings: result.Warnings, Expression: expression, Fragments: fragments,
		ExpressionIncomplete: result.ExpressionIncomplete,
	}
}

func fingerprintSemanticQuery(query *SemanticQuery) querySemanticFingerprint {
	conditions := make([]semanticConditionFingerprint, len(query.Conditions))
	for i := range query.Conditions {
		conditions[i] = fingerprintCondition(query.Conditions[i])
	}
	fragments := make([]semanticExpressionFingerprint, len(query.ExpressionFragments))
	for i, fragment := range query.ExpressionFragments {
		fragments[i] = fingerprintSemanticExpression(fragment)
	}
	var expression *semanticExpressionFingerprint
	if query.Expression != nil {
		fingerprint := fingerprintSemanticExpression(query.Expression)
		expression = &fingerprint
	}
	return querySemanticFingerprint{
		Conditions: conditions, Warnings: query.Warnings, Expression: expression, Fragments: fragments,
		ExpressionIncomplete: query.ExpressionIncomplete,
	}
}

func fingerprintCondition(condition Condition) semanticConditionFingerprint {
	// The fingerprint intentionally excludes source-derived coordinates and
	// display-only metadata while retaining the root filter's ownership IDs.
	//nolint:staticcheck // the selected semantic fields are deliberately partial
	return semanticConditionFingerprint{
		StageID: condition.StageID, InputScopeID: condition.InputScopeID, FieldBinding: condition.FieldBinding,
		Field: condition.Field, Operator: condition.Operator, Value: condition.Value,
		RHS: condition.RHS, ValueReference: condition.ValueReference, Negated: condition.Negated,
		PipeStage: condition.PipeStage, LogicalOp: condition.LogicalOp, Alternatives: condition.Alternatives,
		IsComputed: condition.IsComputed, SourceField: condition.SourceField, Pipeline: condition.Pipeline,
	}
}

func fingerprintConditionExpression(expression *ConditionExpression, conditions []Condition) semanticExpressionFingerprint {
	fingerprint := semanticExpressionFingerprint{Operator: expression.Operator, Scalar: expression.Scalar, Search: expression.Search}
	if expression.Operator == BooleanCondition && expression.ConditionIndex >= 0 && expression.ConditionIndex < len(conditions) {
		condition := fingerprintCondition(conditions[expression.ConditionIndex])
		fingerprint.Condition = &condition
	}
	fingerprint.Children = make([]semanticExpressionFingerprint, len(expression.Children))
	for i, child := range expression.Children {
		fingerprint.Children[i] = fingerprintConditionExpression(child, conditions)
	}
	return fingerprint
}

func fingerprintSemanticExpression(expression *SemanticExpression) semanticExpressionFingerprint {
	fingerprint := semanticExpressionFingerprint{Operator: expression.Operator, Scalar: expression.Scalar, Search: expression.Search}
	if expression.Condition != nil {
		condition := fingerprintCondition(*expression.Condition)
		fingerprint.Condition = &condition
	}
	fingerprint.Children = make([]semanticExpressionFingerprint, len(expression.Children))
	for i, child := range expression.Children {
		fingerprint.Children[i] = fingerprintSemanticExpression(child)
	}
	return fingerprint
}
