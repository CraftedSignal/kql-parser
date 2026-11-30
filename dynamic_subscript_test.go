package kql

import (
	"context"
	"strings"
	"testing"
)

func TestDynamicSubscriptsRemainAuthoredScalar(t *testing.T) {
	for _, predicate := range []string{`Bag[Key] == "value"`, `Bag [Key] == "value"`, `Bag /* gap */ [Key] == "value"`, "Bag // gap\n [Key] == \"value\"", `Bag /* first */ /* second */ [Key] == "value"`, `Bag["literal"][Key /* ] */] == "value"`, `"value" == Bag[Key]`, `Bag[Keys[0]] == "value"`, `Bag[Key][Other] == "value"`, `tolower(Bag[Key]) == "value"`, `isnotempty(Bag[Key])`, `Bag[1 + Offset] == 2`, `parse_json(Value)[Key] == "value"`, `Bag[Key /* ] */] == "value"`} {
		t.Run(predicate, func(t *testing.T) {
			r := ExtractConditions(`T | where ` + predicate)
			if len(r.Errors) > 0 || len(r.Conditions) != 0 || r.Expression == nil || r.Expression.Scalar == nil || r.Expression.Scalar.Text != predicate {
				t.Fatalf("predicate %s: conditions=%#v expression=%#v errors=%v", predicate, r.Conditions, r.Expression, r.Errors)
			}
			s := AnalyzeQuery(`T | where ` + predicate)
			if len(s.Conditions) != 0 || s.Expression == nil || s.Expression.Scalar == nil || s.Expression.Scalar.Text != predicate {
				t.Fatalf("semantic: %#v", s)
			}
		})
	}
}

func TestDynamicSubscriptGroupingLetsAndControls(t *testing.T) {
	r := ExtractConditions(`let key = "name"; T | where not(Bag[Unknown] == "v" or User == "admin") and Bag[Other] == Expected`)
	leaves := scalarLeaves(r.Expression)
	if len(r.Errors) != 0 || len(r.Conditions) != 1 || r.Conditions[0].Field != "User" || len(leaves) != 2 || leaves[0].Text != `Bag[Unknown] == "v"` || leaves[1].Text != `Bag[Other] == Expected` {
		t.Fatalf("grouping: %#v leaves=%#v errors=%v", r.Conditions, leaves, r.Errors)
	}
	for _, q := range []string{`let key = "name"; T | where Bag[key] == "v"`, `let key = SomeFunction(); T | where Bag[key] == "v"`} {
		got := ExtractConditions(q)
		if len(got.Errors) != 0 || len(got.Conditions) != 0 || got.Expression == nil || got.Expression.Scalar == nil || got.Expression.Scalar.Text != `Bag[key] == "v"` {
			t.Fatalf("let: %#v expression=%#v errors=%v", got.Conditions, got.Expression, got.Errors)
		}
	}
	for _, predicate := range []string{`Bag["key"] == "v"`, `Bag.key == "v"`, `Bag._dyn == "v"`, `['Bag[Key]'] == "v"`, `Value == "Bag[Key]"`} {
		got := ExtractConditions(`T | where ` + predicate)
		if len(got.Errors) != 0 || len(got.Conditions) != 1 {
			t.Fatalf("control %s: %#v errors=%v", predicate, got.Conditions, got.Errors)
		}
	}
	for _, predicate := range []string{`Bag[0] == "v"`, `Bag[-1] == "v"`, `Bag[(0)] == "v"`, `Bag[Key] in ("v", "x")`, `Bag[Key] has_any ("v", "x")`, `Bag[Key] between (1 .. 2)`, `Bag[Key // ]
] == "v"`, `Bag[iff(Key == "]", "x", "y")] == "v"`} {
		got := ExtractConditions(`T | where ` + predicate)
		if len(got.Errors) != 0 || len(got.Conditions) != 0 || got.Expression == nil || got.Expression.Scalar == nil || got.Expression.Scalar.Text != predicate {
			t.Fatalf("scalar %s: %#v expression=%#v errors=%v", predicate, got.Conditions, got.Expression, got.Errors)
		}
	}
}

func TestDynamicSubscriptDataflowPreservesBinding(t *testing.T) {
	r := ExtractConditions(`T | extend value = Bag[Key][Other] | where value == "v"`)
	if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Dataflow.Bindings) != 1 || r.Dataflow.Bindings[0].Expression != `Bag[Key][Other]` || r.Dataflow.Bindings[0].Kind != "assignment" {
		t.Fatalf("dataflow: %#v errors=%v", r.Dataflow, r.Errors)
	}
}

func TestDynamicSubscriptCommentsDoNotCreateOpaqueOrigins(t *testing.T) {
	for _, query := range []string{`T | where Bag._dyn == "v" /* Other[Key] */`, `T | where Bag /* [Fake] */ ._dyn == "v"`, "T | where Bag._dyn == \"v\" // Other[Key]\n", `T | where Bag["key"] == "Other[Key]"`} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.Conditions) != 1 {
			t.Fatalf("comment/string control: %#v expression=%#v errors=%v", r.Conditions, r.Expression, r.Errors)
		}
	}
}

func TestDynamicSubscriptResourceBoundaries(t *testing.T) {
	query := `T | where Bag[Key][Other] == "v"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled := ExtractConditionsContext(ctx, query)
	if len(canceled.Errors) == 0 || len(canceled.Conditions) != 0 || canceled.Expression != nil {
		t.Fatalf("canceled: %#v", canceled)
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxTokens = 2 }, func(l *parseLimits) { l.maxWork = 20 }, func(l *parseLimits) { l.maxOutputItems = 1 }} {
		limits := defaultParseLimits()
		configure(&limits)
		got := extractConditionsContext(context.Background(), query, limits)
		if len(got.Errors) == 0 || len(got.Conditions) != 0 || got.Expression != nil {
			t.Fatalf("budget failure returned semantics: %#v", got)
		}
	}
	repeated := `T | where Bag` + strings.Repeat(`[Key]`, 80) + ` == "v"`
	got := ExtractConditions(repeated)
	if len(got.Errors) > 0 || len(got.Conditions) != 0 || got.Expression == nil || got.Expression.Scalar == nil || got.Expression.Scalar.Text != strings.TrimPrefix(repeated, `T | where `) {
		t.Fatalf("repeated subscripts: %#v", got)
	}
}

func TestDynamicSubscriptLetComputedSource(t *testing.T) {
	r := ExtractConditions(`let key = "name"; T | extend value = Bag[key + suffix] | where value == "v"`)
	if len(r.Errors) != 0 || r.ComputedExpressions["value"] != `Bag[key + suffix]` {
		t.Fatalf("computed authored expression lost: %#v errors=%v", r.ComputedExpressions, r.Errors)
	}
}
