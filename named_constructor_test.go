package kql

import "testing"

func TestNamedConstructorArgumentsRemainOpaque(t *testing.T) {
	for _, constructor := range []string{"int", "long", "real", "double", "decimal", "bool", "boolean", "string", "datetime", "date", "timespan", "time", "guid"} {
		for _, value := range []string{"1", "real(nan)", "1 + 2"} {
			atom := "Value == " + constructor + "(value=" + value + ")"
			t.Run(atom, func(t *testing.T) {
				query := "T | where " + atom
				extracted, semantic := ExtractConditions(query), AnalyzeQuery(query)
				if len(extracted.Errors) != 0 || len(semantic.Errors) != 0 || len(extracted.Conditions) != 0 || len(semantic.Conditions) != 0 {
					t.Fatalf("named argument became condition: extract=%+v semantic=%+v", extracted, semantic)
				}
				if extracted.Expression == nil || extracted.Expression.Operator != BooleanScalar || extracted.Expression.Scalar == nil || extracted.Expression.Scalar.Text != atom {
					t.Fatalf("named argument predicate lost: %+v", extracted.Expression)
				}
				if semantic.Expression == nil || semantic.Expression.Operator != BooleanScalar || semantic.Expression.Scalar == nil || semantic.Expression.Scalar.Text != atom {
					t.Fatalf("semantic predicate lost: %+v", semantic.Expression)
				}
			})
		}
	}
}

func TestDynamicNamedArgumentsAreRejectedByKustoSyntax(t *testing.T) {
	for _, value := range []string{"1", "real(nan)", "1 + 2"} {
		if diagnostics := Validate("print x=dynamic(value=" + value + ")"); len(diagnostics) == 0 {
			t.Errorf("oracle-invalid dynamic named argument accepted: %s", value)
		}
	}
}

func TestUnnamedConstructorsKeepLiteralAndComputedDistinction(t *testing.T) {
	for _, literal := range []string{"int(1)", "long(1)", "real(1)", "real(nan)", "real(real(nan))", "double(1)", "decimal(1)", "bool(true)", "boolean(true)", `string("x")`, "datetime(2026-01-01)", "date(null)", "timespan(1d)", "time(1d)", "guid(null)", "dynamic(null)", `dynamic({"value":1})`} {
		result := ExtractConditions("T | where Value == " + literal)
		if len(result.Errors) != 0 || len(result.Conditions) != 1 || result.Conditions[0].RHS == nil || result.Conditions[0].RHS.Kind != OperandTyped || result.Conditions[0].RHS.Source != literal {
			t.Fatalf("unnamed literal %q: %+v", literal, result)
		}
	}
	for _, computed := range []string{"real(1 + 2)", "real(real(value=1))", "int(value=real(+inf))", `real(['value']=1)`} {
		result := ExtractConditions("T | where Value == " + computed)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || result.Expression == nil || result.Expression.Operator != BooleanScalar {
			t.Fatalf("computed constructor %q became literal: %+v", computed, result)
		}
	}
}
