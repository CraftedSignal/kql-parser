package kql

import (
	"strings"
	"testing"
)

func TestSelectorComputedMetadataUsesAuthoredSource(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		expression string
		source     string
	}{
		{"string base", `T | project MixedCase = 'abc'[p + 1]`, `'abc'[p + 1]`, "p"},
		{"nested string base", `T | project MixedCase = 'abc'[p[1]]`, `'abc'[p[1]]`, "p"},
		{"dynamic base", `T | project MixedCase = dynamic([1])[p + 1]`, `dynamic([1])[p + 1]`, "p"},
		{"dynamic base direct field", `T | project MixedCase = dynamic([1])[P]`, `dynamic([1])[P]`, "P"},
		{"uppercase selector field", `T | project MixedCase = 'abc'[P+1]`, `'abc'[P+1]`, "P"},
		{"nested column base", `T | project MixedCase = Payload[p[1]]`, `Payload[p[1]]`, "Payload"},
		{"dynamic literal key", `T | project MixedCase = dynamic([1])['key']`, `dynamic([1])['key']`, ""},
		{"dynamic literal index", `T | project MixedCase = dynamic([1])[0]`, `dynamic([1])[0]`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := ExtractConditions(tc.query)
			if len(result.Errors) != 0 || result.Dataflow == nil || len(result.Dataflow.Bindings) != 1 {
				t.Fatalf("parse result: errors=%v dataflow=%+v", result.Errors, result.Dataflow)
			}
			if got := result.Dataflow.Bindings[0].Expression; got != tc.expression {
				t.Errorf("dataflow expression = %q, want %q", got, tc.expression)
			}
			if got := result.ComputedExpressions["MixedCase"]; got != tc.expression {
				t.Errorf("computed expression = %q, want authored %q", got, tc.expression)
			}
			if got, ok := result.ComputedFields["MixedCase"]; !ok || got != tc.source {
				t.Errorf("computed source field = %q (present=%t), want %q", got, ok, tc.source)
			}
			if _, wrongCase := result.ComputedExpressions["mixedcase"]; wrongCase {
				t.Errorf("computed expression key lost authored casing: %#v", result.ComputedExpressions)
			}
		})
	}
}

func TestSelectorComputedMetadataDoesNotConfuseAuthoredNamesWithPlaceholders(t *testing.T) {
	for _, query := range []string{
		`T | project A = __kql_typed_origin_abc__`,
		`T | extend A = __kql_typed_origin_abc__`,
		`T | project A = _dyn + Payload[p]`,
		`T | extend A = _dyn + Payload[p]`,
		"// π source prefix\nT | project A = 'abc'[p + 1]",
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 {
			t.Fatalf("%q: %v", query, result.Errors)
		}
		var wantExpression, wantField string
		switch {
		case strings.Contains(query, "__kql_typed_origin_abc__"):
			wantExpression, wantField = "__kql_typed_origin_abc__", "__kql_typed_origin_abc__"
		case strings.Contains(query, "_dyn +"):
			wantExpression, wantField = "_dyn + Payload[p]", "_dyn"
		default:
			wantExpression, wantField = `'abc'[p + 1]`, "p"
		}
		if got := result.ComputedExpressions["A"]; got != wantExpression {
			t.Errorf("%q: expression=%q, want %q", query, got, wantExpression)
		}
		if got, ok := result.ComputedFields["A"]; !ok || got != wantField {
			t.Errorf("%q: computed field=%q (present=%t), want %q", query, got, ok, wantField)
		}
	}
}

func TestSelectorComputedMetadataInJoinChild(t *testing.T) {
	result := ExtractConditions(`T | join (U | project MixedCase = 'abc'[p + 1]) on X`)
	if len(result.Errors) != 0 || len(result.Joins) != 1 || result.Joins[0].Subsearch == nil {
		t.Fatalf("join parse: errors=%v joins=%+v", result.Errors, result.Joins)
	}
	child := result.Joins[0].Subsearch
	if child.ComputedExpressions["MixedCase"] != `'abc'[p + 1]` || child.ComputedFields["MixedCase"] != "p" {
		t.Fatalf("join child metadata leaked normalization: fields=%#v expressions=%#v", child.ComputedFields, child.ComputedExpressions)
	}
}

func TestSelectorComputedMetadataAcrossAssignmentsAndBranches(t *testing.T) {
	result := ExtractConditions(`T | project A=dynamic([1])['key'], B=dynamic([2])['other']`)
	if len(result.Errors) != 0 || result.Dataflow == nil || len(result.Dataflow.Bindings) != 2 {
		t.Fatalf("multiple assignments: errors=%v flow=%+v", result.Errors, result.Dataflow)
	}
	for name, expression := range map[string]string{"A": `dynamic([1])['key']`, "B": `dynamic([2])['other']`} {
		if got := result.ComputedExpressions[name]; got != expression {
			t.Errorf("%s expression=%q, want %q", name, got, expression)
		}
		if got := result.ComputedFields[name]; got != "" {
			t.Errorf("%s source field=%q, want empty", name, got)
		}
	}
	for i, expression := range []string{`dynamic([1])['key']`, `dynamic([2])['other']`} {
		if got := result.Dataflow.Bindings[i].Expression; got != expression {
			t.Errorf("binding %d expression=%q, want %q", i, got, expression)
		}
	}

	branch := ExtractConditions(`T | project A=iff(X,Payload[p + 1],Payload[q + 1])`)
	if len(branch.Errors) != 0 || branch.ComputedExpressions["A"] != `iff(X,Payload[p + 1],Payload[q + 1])` || branch.ComputedFields["A"] != "X" {
		t.Fatalf("conditional selector metadata = fields %#v expressions %#v errors %v", branch.ComputedFields, branch.ComputedExpressions, branch.Errors)
	}
	for _, query := range []string{
		`T | project A=dynamic([1])[P] + Q`,
		`T | project A=dynamic([1])[P+1] + Q`,
		`T | project A='abc'[P+1] + Q`,
	} {
		ordered := ExtractConditions(query)
		if len(ordered.Errors) != 0 || ordered.ComputedFields["A"] != "P" {
			t.Errorf("first selector dependency lost in %q: fields=%#v errors=%v", query, ordered.ComputedFields, ordered.Errors)
		}
	}
}
