package kql

import (
	"strings"
	"testing"
)

// Microsoft Kusto.Language tokenizes lowercase int(1) as an IntLiteralToken,
// but INT(1) as an identifier followed by a FunctionCallExpression. Stored
// database functions may use INT as their case-sensitive name; schema-free
// extraction must preserve that call instead of assigning a built-in type.
// https://github.com/microsoft/Kusto-Query-Language/blob/master/src/Kusto.Language/Parser/TokenParser.cs
func TestTypedConstructorsPreserveFunctionNameCase(t *testing.T) {
	for _, name := range []string{"int", "long", "real", "double", "decimal", "bool", "boolean", "string", "datetime", "date", "timespan", "time", "guid", "dynamic"} {
		for _, spelling := range []string{strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:]} {
			predicate := "Column == " + spelling + "(1)"
			for _, form := range []struct {
				text       string
				negated    bool
				conditions int
			}{{predicate, false, 0}, {"not(" + predicate + ")", true, 0}, {predicate + " or Marker == 1", false, 1}} {
				query := "T | where " + form.text
				for api, r := range namedPredicateParseAPIs(query) {
					leaves := scalarLeaves(r.Expression)
					if len(r.Errors) > 0 || len(r.Conditions) != form.conditions || len(leaves) != 1 || leaves[0].Text != predicate || leaves[0].Negated != form.negated {
						t.Fatalf("%s misclassified %s: %+v", api, query, r)
					}
					if form.conditions == 1 && (r.Conditions[0].Field != "Marker" || r.Expression.Operator != BooleanOr) {
						t.Fatalf("%s lost sibling ownership: %+v", api, r)
					}
				}
				for api, r := range namedPredicateSemanticAPIs(query) {
					leaf := r.Expression
					if form.conditions == 1 && leaf != nil && len(leaf.Children) == 2 {
						leaf = leaf.Children[0]
					}
					if len(r.Errors) > 0 || len(r.Conditions) != form.conditions || leaf == nil || leaf.Scalar == nil || leaf.Scalar.Text != predicate || leaf.Scalar.Negated != form.negated {
						t.Fatalf("%s misclassified %s: %+v", api, query, r)
					}
				}
			}
		}
	}
}

func TestTypedConstructorCaseControls(t *testing.T) {
	for _, call := range []string{"int(1)", "real(1)", "bool(true)", "datetime(2026-01-01)"} {
		for api, r := range namedPredicateParseAPIs("T | where Column == " + call) {
			if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Kind != OperandTyped || r.Conditions[0].RHS.Source != call || r.Conditions[0].RHS.Type != strings.SplitN(call, "(", 2)[0] {
				t.Fatalf("%s lowercase literal %s: %+v", api, call, r)
			}
		}
	}
	for _, prefix := range []string{"", "let INT = (v:long) {v+1}; ", "let Int = (v:long) {v+1}; "} {
		for _, call := range []string{"INT(1)", "Int(1)", "toint(1)", "TOINT(1)", "custom(1)", "INT(value=1)"} {
			query := prefix + "T | where Column == " + call
			for api, r := range namedPredicateParseAPIs(query) {
				if len(r.Errors) > 0 || len(r.Conditions) != 0 || len(scalarLeaves(r.Expression)) != 1 {
					t.Fatalf("%s function control %s: %+v", api, query, r)
				}
			}
			for api, r := range namedPredicateSemanticAPIs(query) {
				if len(r.Errors) > 0 || len(r.Conditions) != 0 || r.Expression == nil || r.Expression.Scalar == nil || r.Expression.Scalar.Text != "Column == "+call {
					t.Fatalf("%s semantic function control %s: %+v", api, query, r)
				}
			}
		}
	}
}

func TestTypedConstructorCaseNestedAndReversed(t *testing.T) {
	for _, predicate := range []string{"INT(1) == Column", "Column == int(INT(1))", "Column == int(INT(1)) or Marker == 1"} {
		want := 0
		if strings.Contains(predicate, "Marker") {
			want = 1
		}
		for api, r := range namedPredicateParseAPIs("T | where " + predicate) {
			if len(r.Errors) > 0 || len(r.Conditions) != want || len(scalarLeaves(r.Expression)) != 1 {
				t.Fatalf("%s lost function: %+v", api, r)
			}
		}
	}
}
