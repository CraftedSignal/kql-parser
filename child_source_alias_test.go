package kql

import (
	"context"
	"reflect"
	"testing"
)

func TestJoinChildSourceInventoryInheritsOrderedAsBindings(t *testing.T) {
	for _, tc := range []struct {
		query    string
		children [][]string
	}{
		{`T | as U | join (U | where X==1) on Id`, [][]string{nil}},
		{`T | as U | join (V | join (U) on Id) on Id`, [][]string{{"V"}}},
		{`T | join (V | as U) on Id | join (U) on Id`, [][]string{{"V"}, nil}},
		{`T | join (U) on Id | as U`, [][]string{{"U"}}},
		{`T | as U | join (u) on Id`, [][]string{{"u"}}},
		{`T | as U | join (database("D").U) on Id`, [][]string{{"U"}}},
		{`T | as U | join (table("U")) on Id`, [][]string{{"U"}}},
		{`T | as ['源 U'] | join (['源 U']) on Id`, [][]string{nil}},
		{`let F=(){V | as U}; T | join (U) on Id`, [][]string{{"U"}}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			extracts := map[string]*ParseResult{"extract": ExtractConditions(tc.query), "context": ExtractConditionsContext(context.Background(), tc.query), "declarations": ExtractConditionsWithDeclarations(tc.query), "declarationsContext": ExtractConditionsWithDeclarationsContext(context.Background(), tc.query)}
			for name, r := range extracts {
				if len(r.Errors) > 0 {
					t.Fatalf("%s errors=%v", name, r.Errors)
				}
				for i, want := range tc.children {
					child := r.Joins[i].Subsearch
					if len(want) == 0 && (child.Dataflow.Complete || child.Dataflow.Scopes[0].SourceKind != "as") {
						t.Errorf("%s child%d alias graph must retain unresolved as source: %+v", name, i, child.Dataflow)
					}
					got := child.DataSources
					if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
						t.Errorf("%s child%d=%v want %v", name, i, got, want)
					}
				}
				if len(r.Joins[0].Subsearch.Joins) > 0 && len(r.Joins[0].Subsearch.Joins[0].Subsearch.DataSources) > 0 {
					t.Errorf("%s nested aliases are physical: %v", name, r.Joins[0].Subsearch.Joins[0].Subsearch.DataSources)
				}
			}
			semantics := map[string]*SemanticQuery{"semantic": AnalyzeQuery(tc.query), "context": AnalyzeQueryContext(context.Background(), tc.query), "declarations": AnalyzeQueryWithDeclarations(tc.query), "declarationsContext": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.query)}
			for name, r := range semantics {
				for i, want := range tc.children {
					got := r.Joins[i].Subquery.DataSources
					if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
						t.Errorf("%s child%d=%v want %v", name, i, got, want)
					}
				}
			}
		})
	}
}

func TestJoinChildUnionAliasInputsRemainOpaque(t *testing.T) {
	for _, q := range []string{`T | as U | join (union U, V) on Id`, `T | as U | join (V | union U) on Id`} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 {
			t.Fatal(r.Errors)
		}
		child := r.Joins[0].Subsearch
		if !reflect.DeepEqual(child.DataSources, []string{"V"}) {
			t.Fatalf("sources=%v", child.DataSources)
		}
		found := false
		for _, scope := range child.Dataflow.Scopes {
			if scope.Source == "U" {
				found = true
				if scope.SourceKind != "as" || scope.Mode != "opaque" {
					t.Errorf("%s: alias scope=%+v", q, scope)
				}
			}
		}
		if !found {
			t.Fatalf("missing U scope: %+v", child.Dataflow)
		}
	}
}

func TestInheritedSourceAliasesRemainBounded(t *testing.T) {
	bindings := []sourceAliasBinding{{name: "U", start: 5, end: 100}, {name: "Later", start: 25, end: 100}, {name: "Expired", start: 0, end: 10}}
	got := inheritedSourceAliases(bindings, kqlByteSpan{10, 20}, nil)
	if !reflect.DeepEqual(got, []sourceAliasBinding{{name: "U", start: 0, end: 10}}) {
		t.Fatalf("inherited=%+v", got)
	}
	limits := defaultParseLimits()
	limits.maxMetadataItems = 0
	b, stop := newParseBudget(context.Background(), limits)
	defer stop()
	func() {
		defer requireBudgetAbort(t, "metadata")
		inheritedSourceAliases(bindings, kqlByteSpan{10, 20}, b)
	}()
	limits = defaultParseLimits()
	limits.maxWork = 0
	b2, stop2 := newParseBudget(context.Background(), limits)
	defer stop2()
	func() { defer requireBudgetAbort(t, "work"); inheritedSourceAliases(bindings, kqlByteSpan{10, 20}, b2) }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q := `T | as U | join (U | where X==1) on X`
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q)} {
		if len(r.Errors) == 0 || r.Dataflow != nil || len(r.DataSources) != 0 {
			t.Fatalf("canceled extraction retained result: %+v", r)
		}
	}
	for _, r := range []*SemanticQuery{AnalyzeQueryContext(ctx, q), AnalyzeQueryWithDeclarationsContext(ctx, q)} {
		if len(r.Errors) == 0 || r.Dataflow != nil || len(r.DataSources) != 0 {
			t.Fatalf("canceled analysis retained result: %+v", r)
		}
	}
}
