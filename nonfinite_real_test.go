package kql

import "testing"

// Microsoft defines these as real literals, not references to nan/inf columns:
// https://learn.microsoft.com/en-us/kusto/query/scalar-data-types/real#real-literals
func TestNonfiniteRealLiteralOperands(t *testing.T) {
	for _, literal := range []string{"real(nan)", "real(+inf)", "real(-inf)", "real( + inf )"} {
		for _, operator := range []string{"==", ">", "<"} {
			query := "T | where Value " + operator + " " + literal
			extracted, semantic := ExtractConditions(query), AnalyzeQuery(query)
			for name, r := range map[string]struct {
				conditions []Condition
				errors     []string
			}{"extract": {extracted.Conditions, extracted.Errors}, "analyze": {semantic.Conditions, semantic.Errors}} {
				if len(r.errors) != 0 || len(r.conditions) != 1 {
					t.Fatalf("%s %q: conditions=%+v errors=%v", name, query, r.conditions, r.errors)
				}
				condition := r.conditions[0]
				if condition.Field != "Value" || condition.Operator != operator || condition.RHS == nil || condition.RHS.Kind != OperandTyped || condition.RHS.Type != "real" || condition.RHS.Source != literal || len(condition.RHS.Items) != 0 {
					t.Fatalf("%s %q: condition=%+v RHS=%+v", name, query, condition, condition.RHS)
				}
			}
			if extracted.Expression == nil || extracted.Expression.Operator != BooleanCondition {
				t.Fatalf("literal comparison became opaque: %+v", extracted.Expression)
			}
		}
	}
}

func TestNonfiniteRealMembership(t *testing.T) {
	result := ExtractConditions(`T | where Value in (real(nan), real(+inf), real(-inf))`)
	if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Conditions[0].RHS == nil || result.Conditions[0].RHS.Kind != OperandList || len(result.Conditions[0].RHS.Items) != 3 {
		t.Fatalf("membership: %+v", result)
	}
	for i, source := range []string{"real(nan)", "real(+inf)", "real(-inf)"} {
		if item := result.Conditions[0].RHS.Items[i]; item.Kind != OperandTyped || item.Type != "real" || item.Source != source {
			t.Fatalf("item %d: %+v", i, item)
		}
	}
}

func TestNonfiniteSpellingDoesNotTurnFieldsOrFunctionsIntoConstants(t *testing.T) {
	for _, expression := range []string{`real(['nan'])`, `real(+['inf'])`, `real(nan + 1)`, `custom(nan)`, `real(value=nan)`} {
		query := "T | where Value == " + expression
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || result.Expression == nil || result.Expression.Operator != BooleanScalar {
			t.Fatalf("%q became a literal: %+v", query, result)
		}
	}
	for _, field := range []string{"nan", "inf"} {
		result := ExtractConditions("T | where Value == " + field)
		if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Conditions[0].RHS == nil || result.Conditions[0].RHS.Kind != OperandField || result.Conditions[0].RHS.Value != field {
			t.Fatalf("field %q became a constant: %+v", field, result)
		}
	}
	result := ExtractConditions(`T | where Value == real("nan")`)
	if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Conditions[0].RHS == nil || len(result.Conditions[0].RHS.Items) != 1 || result.Conditions[0].RHS.Items[0].Kind != OperandString {
		t.Fatalf("quoted constructor payload changed: %+v", result)
	}
}

func TestNonfiniteRealLiteralOnLeft(t *testing.T) {
	result := ExtractConditions(`T | where real(-inf) < Value`)
	if len(result.Errors) != 0 || len(result.Conditions) != 1 {
		t.Fatalf("reversed comparison: %+v", result)
	}
	condition := result.Conditions[0]
	if condition.Field != "Value" || condition.Operator != ">" || condition.RHS == nil || condition.RHS.Kind != OperandTyped || condition.RHS.Source != "real(-inf)" {
		t.Fatalf("reversed nonfinite bound changed: %+v RHS=%+v", condition, condition.RHS)
	}
}
