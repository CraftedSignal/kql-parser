package kql

import (
	"context"
	"testing"
)

func TestPredicateBindingScalarEquality(t *testing.T) {
	a := &ScalarPredicate{Text: "X has_any(R)", TabularInputs: []ScalarTabularInput{{InvocationID: "i0", OperandOrdinal: 0, ColumnOrdinal: 0}}}
	b := cloneScalarPredicate(a)
	if !equalScalarPredicate(a, b, nil) {
		t.Fatal("clone differs")
	}
	b.TabularInputs[0].InvocationID = "i1"
	if equalScalarPredicate(a, b, nil) {
		t.Fatal("different invocation equal")
	}
	b = cloneScalarPredicate(a)
	b.TabularInputs[0].OperandOrdinal = 1
	if equalScalarPredicate(a, b, nil) {
		t.Fatal("different operand equal")
	}
	b = cloneScalarPredicate(a)
	b.TabularInputs[0].ColumnOrdinal = 1
	if equalScalarPredicate(a, b, nil) {
		t.Fatal("different column equal")
	}
	if a.TabularInputs[0].InvocationID != "i0" || a.TabularInputs[0].ColumnOrdinal != 0 {
		t.Fatal("clone shares storage")
	}
}

func TestPredicateBindingRoleControls(t *testing.T) {
	for _, q := range []string{
		`let R=U | where Flag==1 | project K; T | extend R=dynamic(["column"]) | where X has_any(R)`,
		`let R=dynamic(["one","two"]); T | where X has_any(R)`,
		`let R=U | where Flag==1 | project K; T | where X=="has_any(R)"`,
		`let R=U | where Flag==1 | project K; T | where X has_any(Unknown)`,
		`let R=U | where Flag==1 | project K; T | where X has_any(R[0])`,
		`let R=U | where Flag==1 | project K; T | where X has_any(R, "x")`,
	} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if r.BindingGraph != nil && len(r.BindingGraph.Invocations) > 0 {
				t.Fatalf("invented tabular dependency: %#v", r.BindingGraph)
			}
		})
	}
}

func TestPredicateBindingResolution(t *testing.T) {
	for _, tc := range []struct {
		name, query, resolution string
		links                   int
	}{
		{"open", `let R=U | project K; T | where X has_any(R)`, "schema_dependent", 1},
		{"closed absence", `let R=U | project K; datatable(X:string)["a"] | where X has_any(R)`, "lexical", 1},
		{"closed collision", `let R=U | project K; datatable(X:string,R:dynamic)["a",dynamic(["a"])] | where X has_any(R)`, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions(tc.query)
			if len(r.Errors) > 0 || r.Expression == nil || r.Expression.Scalar == nil {
				t.Fatalf("result: %#v", r)
			}
			links := r.Expression.Scalar.TabularInputs
			if len(links) != tc.links {
				t.Fatalf("links=%+v", links)
			}
			if tc.links == 0 {
				if r.BindingGraph != nil && len(r.BindingGraph.Invocations) > 0 {
					t.Fatal("collision evaluated lexical candidate")
				}
				return
			}
			link := links[0]
			if link.Resolution != tc.resolution {
				t.Fatalf("link=%+v", link)
			}
			if tc.resolution == "schema_dependent" {
				if link.ColumnAlternative == nil || link.ColumnAlternative.ScopeID != r.Expression.Scalar.InputScopeID || link.ColumnAlternative.Kind != "unknown" {
					t.Fatalf("alternative=%+v", link.ColumnAlternative)
				}
			} else if link.ColumnAlternative != nil {
				t.Fatalf("unexpected alternative: %+v", link)
			}
		})
	}
}

func TestPredicateBindingRejectsForgedLinks(t *testing.T) {
	for name, mutate := range map[string]func(*ParseResult){"missing invocation": func(r *ParseResult) { r.Expression.Scalar.TabularInputs[0].InvocationID = "missing" }, "bad ordinal": func(r *ParseResult) { r.Expression.Scalar.TabularInputs[0].ColumnOrdinal = 1 }, "bad resolution": func(r *ParseResult) { r.Expression.Scalar.TabularInputs[0].Resolution = "guessed" }, "missing alternative": func(r *ParseResult) { r.Expression.Scalar.TabularInputs[0].ColumnAlternative = nil }, "wrong alternative scope": func(r *ParseResult) { r.Expression.Scalar.TabularInputs[0].ColumnAlternative.ScopeID = "missing" }, "unmarked invocation": func(r *ParseResult) { r.BindingGraph.Invocations[0].PredicateResolution = "" }} {
		t.Run(name, func(t *testing.T) {
			r := ExtractConditions(`let R=U | project K; T | where X has_any(R)`)
			if r.Expression == nil || r.Expression.Scalar == nil || len(r.Expression.Scalar.TabularInputs) != 1 {
				t.Fatalf("fixture: %#v", r)
			}
			mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				if recover() == nil {
					t.Fatal("forged dependency accepted")
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}

func TestPredicateBindingRepeatedOccurrencesAndBounds(t *testing.T) {
	q := `let R=U | where Flag==1 | project K; T | where X has_any(R) or Y has_any(R)`
	a := ExtractConditions(q)
	b := ExtractConditions(q)
	if len(a.Errors) > 0 || a.Expression == nil || len(a.Expression.Children) != 2 || a.BindingGraph == nil || len(a.BindingGraph.Invocations) != 2 {
		t.Fatalf("occurrences: %#v", a)
	}
	x, y := a.Expression.Children[0].Scalar, a.Expression.Children[1].Scalar
	if x == nil || y == nil || len(x.TabularInputs) != 1 || len(y.TabularInputs) != 1 || x.TabularInputs[0].InvocationID == y.TabularInputs[0].InvocationID || a.BindingGraph.Invocations[0].Body == a.BindingGraph.Invocations[1].Body {
		t.Fatal("occurrences are not independent")
	}
	x.TabularInputs[0].ColumnAlternative.Kind = "mutated"
	if y.TabularInputs[0].ColumnAlternative.Kind != "unknown" || b.Expression.Children[0].Scalar.TabularInputs[0].ColumnAlternative.Kind != "unknown" {
		t.Fatal("alternatives share mutable state")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, limits)} {
		if len(r.Errors) == 0 || len(r.Conditions) != 0 || r.Expression != nil || r.BindingGraph != nil || r.Dataflow != nil {
			t.Fatalf("partial bounded result: %#v", r)
		}
	}
}

func TestPredicateBindingUnicodeAndCommentSource(t *testing.T) {
	q := `let ['資料']=U | project K; T | where X has_any( /* comment */ ['資料'] )`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || r.Expression == nil || r.Expression.Scalar == nil || len(r.Expression.Scalar.TabularInputs) != 1 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 {
		t.Fatalf("result: %#v", r)
	}
	span := r.BindingGraph.Invocations[0].SourceSpan
	if span.StartByte < 0 || span.EndByte > len(q) || q[span.StartByte:span.EndByte] != `['資料']` {
		t.Fatalf("authored span: %+v", span)
	}
}

func TestPredicateBindingMetadataBudgetBoundaryIsAtomic(t *testing.T) {
	queries := []string{
		`let R = T | project X; Events | where Name has_any(R)`,
		`Events | summarize arg_max(Time, *) by User | distinct User`,
		`let P = dynamic(["High", "Medium"]); let R = T | where Level has_any(P) | summarize arg_max(Time, *) by User | distinct User; Events | where Name has_any(R)`,
	}
	for _, q := range queries {
		t.Run(q, func(t *testing.T) {
			limits := defaultParseLimits()
			low, high := 0, limits.maxMetadataBytes
			for high-low > 1 {
				mid := low + (high-low)/2
				limits.maxMetadataBytes = mid
				result := extractConditionsContext(context.Background(), q, limits)
				if len(result.Errors) == 0 {
					high = mid
				} else {
					low = mid
				}
			}
			limits.maxMetadataBytes = low
			failed := extractConditionsContext(context.Background(), q, limits)
			if len(failed.Errors) == 0 || failed.Dataflow != nil || len(failed.Conditions) != 0 || failed.Expression != nil {
				t.Fatalf("metadata abort exposed partial output: %+v", failed)
			}
			limits.maxMetadataBytes = high
			passed := extractConditionsContext(context.Background(), q, limits)
			if len(passed.Errors) != 0 || passed.Dataflow == nil {
				t.Fatalf("exact metadata boundary did not complete: %+v", passed)
			}
		})
	}
}
