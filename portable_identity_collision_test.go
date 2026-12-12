package kql

import (
	"context"
	"testing"
)

func TestPortableConditionIdentitySeparatesDelimiters(t *testing.T) {
	cases := [][2]Condition{
		{{Field: "a|==|b", Operator: "==", Value: "c"}, {Field: "a", Operator: "==", Value: "b|==|c"}},
		{{Field: "f", Operator: "in", Alternatives: []string{"a\x00b", "c"}}, {Field: "f", Operator: "in", Alternatives: []string{"a", "b\x00c"}}},
	}
	for _, pair := range cases {
		if containsCondition([]Condition{pair[0]}, pair[1]) {
			t.Errorf("distinct conditions collide: %+v / %+v", pair[0], pair[1])
		}
	}
}

func TestPortableOperandCoverageIdentity(t *testing.T) {
	base := Condition{Field: "A", Operator: "==", Value: "1", RHS: &Operand{Kind: OperandString, Value: "1", Source: `'1'`}}
	equivalent := base
	equivalent.RHS = &Operand{Kind: OperandString, Value: "1", Source: `"1"`}
	if !containsCondition([]Condition{base}, equivalent) {
		t.Fatal("equivalent authored string spellings should match")
	}
	for name, other := range map[string]Condition{
		"number":  {Field: "A", Operator: "==", Value: "1", RHS: &Operand{Kind: OperandNumber, Value: "1", Source: "1"}},
		"unknown": {Field: "A", Operator: "==", Value: "1"},
		"negated": {Field: "A", Operator: "==", Value: "1", RHS: base.RHS, Negated: true},
	} {
		if containsCondition([]Condition{base}, other) {
			t.Errorf("different %s matched", name)
		}
	}
	first := &Operand{Kind: OperandTyped, Type: "datetime", Source: "datetime(2020-01-01)"}
	second := &Operand{Kind: OperandTyped, Type: "datetime", Source: "datetime(2021-01-01)"}
	if portableOperandIdentity(first) == portableOperandIdentity(second) {
		t.Fatal("different unevaluated constructors matched")
	}
}

func TestPortablePredicatesPreserveFieldCase(t *testing.T) {
	got := extractPortablePredicatesWithLists(`T | where A == 'x' and a == 'x'`, nil)
	if len(got) != 2 {
		t.Fatalf("distinct case-sensitive fields lost: %+v", got)
	}
}

func TestPortableLetPreservesFieldCase(t *testing.T) {
	got := ExtractConditions(`let x = T | where A == 'x' and a == 'x'; x`)
	fields := map[string]bool{}
	body := legacyOwnedBody(t, got, "x")
	for _, condition := range body.Conditions {
		fields[condition.Field] = true
	}
	if !fields["A"] || !fields["a"] {
		t.Fatalf("distinct case-sensitive fields lost: %+v errors=%v", got.Conditions, got.Errors)
	}
}

func TestPortableLetPreservesTypedPredicatesAcrossAPIs(t *testing.T) {
	queries := []string{
		`let L=(T | where A=='x' and a=='x'); L`,
		"let L=(T | where a in ('x','b\x00c') and a in ('x','b','c')); L",
		`let L=(T | where a==1 and a=='1'); L`,
	}
	for _, query := range queries {
		for api, conditions := range map[string][]Condition{
			"extract":         legacyOwnedBody(t, ExtractConditions(query), "L").Conditions,
			"extract context": legacyOwnedBody(t, ExtractConditionsContext(context.Background(), query), "L").Conditions,
			"analyze":         legacyOwnedBody(t, AnalyzeQuery(query), "L").Conditions,
			"analyze context": legacyOwnedBody(t, AnalyzeQueryContext(context.Background(), query), "L").Conditions,
		} {
			if len(conditions) != 2 {
				t.Errorf("%s: distinct predicates lost for %q: %+v", api, query, conditions)
			}
		}
	}
}
