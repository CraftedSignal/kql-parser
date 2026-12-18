package kql

import (
	"context"
	"strings"
	"testing"
)

const searchBindingRepeatedQuery = `let IDs=T|where Flag=="bad"|project Key; search in (U) Key has_any(IDs) or Other has_any(IDs)`

// Failure modes fixed before production: shared mutable occurrence graphs,
// borrowed owners/spans, wrong links/alternatives and partial bounded output.
func TestSearchTabularBindingCloneAndOccurrenceOwnership(t *testing.T) {
	a, b := ExtractConditions(searchBindingRepeatedQuery), ExtractConditions(searchBindingRepeatedQuery)
	if a.Expression == nil || a.Expression.Search == nil || a.BindingGraph == nil || len(a.BindingGraph.Invocations) != 2 {
		t.Fatalf("missing repeated owned search: %#v", a)
	}
	s := a.Expression.Search
	c := cloneSearchPredicate(s, newTestParseBudget(t))
	if !equalSearchPredicate(s, c, newTestParseBudget(t)) {
		t.Fatal("clone differs")
	}
	if s.TabularInputs[0].InvocationID == s.TabularInputs[1].InvocationID || a.BindingGraph.Invocations[0].Body == a.BindingGraph.Invocations[1].Body {
		t.Fatal("reused occurrence")
	}
	c.TabularInputs[0].ColumnAlternative.Kind = "mutated"
	c.SourceSpan.StartByte++
	if s.TabularInputs[0].ColumnAlternative.Kind != "unknown" || b.Expression.Search.SourceSpan.StartByte != s.SourceSpan.StartByte || s.TabularInputs[1].ColumnAlternative.Kind != "unknown" {
		t.Fatal("clone or sibling aliases mutable metadata")
	}
	if equalSearchPredicate(s, c, newTestParseBudget(t)) {
		t.Fatal("changed clone equal")
	}
}

func newTestParseBudget(t *testing.T) *parseBudget {
	t.Helper()
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	t.Cleanup(cancel)
	return b
}

func TestSearchTabularBindingRejectsForgedOwnership(t *testing.T) {
	mutations := map[string]func(*ParseResult){
		"missing invocation":      func(r *ParseResult) { r.Expression.Search.TabularInputs[0].InvocationID = "missing" },
		"reused occurrence":       func(r *ParseResult) { r.Expression.Search.TabularInputs[1] = r.Expression.Search.TabularInputs[0] },
		"borrowed scope":          func(r *ParseResult) { r.Expression.Search.InputScopeID = r.Dataflow.OutputScopeID },
		"wrong stage":             func(r *ParseResult) { r.Expression.Search.StageID = "missing" },
		"wrong environment":       func(r *ParseResult) { r.Expression.Search.EnvironmentID = "missing" },
		"missing containing span": func(r *ParseResult) { r.Expression.Search.SourceSpan = nil },
		"wrong containing span":   func(r *ParseResult) { r.Expression.Search.SourceSpan.StartByte++ },
		"wrong operand span":      func(r *ParseResult) { r.BindingGraph.Invocations[0].SourceSpan.StartByte++ },
		"wrong spelling":          func(r *ParseResult) { r.Expression.Search.Text = "ids" + r.Expression.Search.Text[3:] },
		"wrong declaration":       func(r *ParseResult) { r.BindingGraph.Invocations[0].DeclarationID = "missing" },
		"wrong parent":            func(r *ParseResult) { r.BindingGraph.Invocations[0].ParentID = "i1" },
		"wrong ordinal":           func(r *ParseResult) { r.Expression.Search.TabularInputs[0].OperandOrdinal = 1 },
		"wrong output column":     func(r *ParseResult) { r.Expression.Search.TabularInputs[0].ColumnOrdinal = 1 },
		"missing alternative":     func(r *ParseResult) { r.Expression.Search.TabularInputs[0].ColumnAlternative = nil },
		"wrong alternative scope": func(r *ParseResult) { r.Expression.Search.TabularInputs[0].ColumnAlternative.ScopeID = "missing" },
		"lexical alternative": func(r *ParseResult) {
			r.Expression.Search.TabularInputs[0].Resolution = "lexical"
			r.BindingGraph.Invocations[0].PredicateResolution = "lexical"
		},
		"missing complete output": func(r *ParseResult) { r.BindingGraph.Invocations[0].Body.Dataflow = nil },
		"reused mutable body":     func(r *ParseResult) { r.BindingGraph.Invocations[1].Body = r.BindingGraph.Invocations[0].Body },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			r := ExtractConditions(searchBindingRepeatedQuery)
			if r.Expression == nil || r.Expression.Search == nil || len(r.Expression.Search.TabularInputs) != 2 {
				t.Fatal("fixture missing links")
			}
			mutate(r)
			defer func() {
				if recover() == nil {
					t.Fatal("forged ownership accepted")
				}
			}()
			finalizeDataflow(r, newTestParseBudget(t))
		})
	}
}

func TestSearchTabularBindingBounds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, searchBindingRepeatedQuery), ExtractConditionsWithDeclarationsContext(ctx, searchBindingRepeatedQuery)} {
		if len(r.Errors) == 0 || r.Expression != nil || r.Dataflow != nil || r.BindingGraph != nil || len(r.Conditions) != 0 {
			t.Fatalf("canceled partial output: %#v", r)
		}
	}
	for _, kind := range []string{"work", "tokens", "input", "output", "metadata", "nesting"} {
		t.Run(kind, func(t *testing.T) {
			limits := defaultParseLimits()
			query := searchBindingRepeatedQuery
			switch kind {
			case "work":
				limits.maxWork = 1
			case "tokens":
				limits.maxTokens = 1
			case "input":
				limits.maxInputBytes = 1
			case "output":
				limits.maxOutputItems = 1
			case "metadata":
				limits.maxMetadataItems = 1
			case "nesting":
				limits.maxNestingDepth = 1
				query = strings.Replace(query, "has_any(IDs)", "has_any((IDs))", 1)
			}
			r := extractConditionsContext(context.Background(), query, limits)
			if len(r.Errors) == 0 || r.Expression != nil || r.Dataflow != nil || r.BindingGraph != nil || len(r.Conditions) != 0 {
				t.Fatalf("bounded partial output: %#v", r)
			}
		})
	}
}
