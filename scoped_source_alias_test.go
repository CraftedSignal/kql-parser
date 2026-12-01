package kql

import (
	"context"
	"reflect"
	"testing"
)

func TestImplicitBodySourceAliasScopes(t *testing.T) {
	for _, tc := range []struct {
		q              string
		sources, child []string
		alias          bool
	}{
		{`T | mv-apply Z=dynamic([1]) on (as U | project X) | join (U) on X`, []string{"T"}, nil, true},
		{`T | mv-apply Z=dynamic([1]) on (as U | project X) | join (V | join (U) on X) on X`, []string{"T", "V"}, []string{"V"}, false},
		{`T | mv-apply Z=dynamic([1]) on (project X | as U) | join (U) on X`, []string{"T"}, nil, true},
		{`T | join (U) on X | mv-apply Z=dynamic([1]) on (as U | project X)`, []string{"T", "U"}, []string{"U"}, false},
		{`T | partition by X (as U | project X) | join (U) on X`, []string{"T", "U"}, []string{"U"}, false},
		{`T | partition by X (project X | as U) | join (U) on X`, []string{"T", "U"}, []string{"U"}, false},
		{`T | as U | partition by X (project X | as U) | join (U) on X`, []string{"T"}, nil, true},
	} {
		t.Run(tc.q, func(t *testing.T) {
			assertShortSourceAPIs(t, tc.q, tc.sources)
			results := map[string]*ParseResult{"extract": ExtractConditions(tc.q), "context": ExtractConditionsContext(context.Background(), tc.q), "declarations": ExtractConditionsWithDeclarations(tc.q), "declarationsContext": ExtractConditionsWithDeclarationsContext(context.Background(), tc.q)}
			for name, r := range results {
				if len(r.Errors) > 0 {
					t.Fatalf("%s: %v", name, r.Errors)
				}
				if !reflect.DeepEqual(r.DataSources, tc.sources) {
					t.Errorf("%s sources=%v want %v", name, r.DataSources, tc.sources)
				}
				child := r.Joins[0].Subsearch
				if len(child.DataSources) != len(tc.child) || len(tc.child) > 0 && !reflect.DeepEqual(child.DataSources, tc.child) {
					t.Errorf("%s child=%v want %v", name, child.DataSources, tc.child)
				}
				if len(tc.child) == 1 && tc.child[0] == "U" && (child.Dataflow == nil || !child.Dataflow.Complete || child.Dataflow.Scopes[0].SourceKind == "as") {
					t.Errorf("%s physical source incorrectly bound: %+v", name, child.Dataflow)
				}
				if tc.alias && (child.Dataflow == nil || child.Dataflow.Complete || child.Dataflow.Scopes[0].SourceKind != "as") {
					t.Errorf("%s alias asserted physical: %+v", name, child.Dataflow)
				}
				if len(child.Joins) > 0 && len(child.Joins[0].Subsearch.DataSources) > 0 {
					t.Errorf("%s nested alias physical: %v", name, child.Joins[0].Subsearch.DataSources)
				}
			}
			for name, r := range map[string]*SemanticQuery{"semantic": AnalyzeQuery(tc.q), "context": AnalyzeQueryContext(context.Background(), tc.q), "declarations": AnalyzeQueryWithDeclarations(tc.q), "declarationsContext": AnalyzeQueryWithDeclarationsContext(context.Background(), tc.q)} {
				if len(r.Errors) > 0 {
					t.Fatalf("%s: %v", name, r.Errors)
				}
				if !reflect.DeepEqual(r.DataSources, tc.sources) {
					t.Errorf("%s sources=%v want %v", name, r.DataSources, tc.sources)
				}
				child := r.Joins[0].Subquery
				if len(child.DataSources) != len(tc.child) || len(tc.child) > 0 && !reflect.DeepEqual(child.DataSources, tc.child) {
					t.Errorf("%s child=%v want %v", name, child.DataSources, tc.child)
				}
				if len(tc.child) == 1 && tc.child[0] == "U" && (child.Dataflow == nil || !child.Dataflow.Complete || child.Dataflow.Scopes[0].SourceKind == "as") {
					t.Errorf("%s physical source incorrectly bound: %+v", name, child.Dataflow)
				}
				if tc.alias && (child.Dataflow == nil || child.Dataflow.Complete || child.Dataflow.Scopes[0].SourceKind != "as") {
					t.Errorf("%s alias asserted physical: %+v", name, child.Dataflow)
				}
			}
		})
	}
}

func TestSourceAliasScopeFramesHonorBudgets(t *testing.T) {
	query := `T | mv-apply Z=dynamic([1]) on (as U | project X) | join (U) on X`
	tokens := searchTokens(query, nil)
	for _, kind := range []string{"work", "metadata"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			if kind == "work" {
				limits.maxWork = 0
			} else {
				limits.maxMetadataItems = 0
			}
			budget, stop := newParseBudget(context.Background(), limits)
			defer stop()
			defer requireBudgetAbort(t, kind)
			sourceAliasScopeEnds(query, tokens, budget)
		})
	}
}
