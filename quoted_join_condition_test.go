package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestQuotedJoinConditionMetadata(t *testing.T) {
	for _, tc := range []struct {
		on                  string
		common, left, right []string
	}{
		{`['X X']`, []string{"X X"}, nil, nil},
		{`$left.['A A'] == $right.['B B']`, nil, []string{"A A"}, []string{"B B"}},
		{`(['X X']) and (($left.['A A'] == $right.['B B']))`, []string{"X X"}, []string{"A A"}, []string{"B B"}},
		{`['X X'], $left.A == $right.['B B'], ['X X'], $left.['源 A'] == $right.B`, []string{"X X", "X X"}, []string{"A", "源 A"}, []string{"B B", "B"}},
	} {
		t.Run(tc.on, func(t *testing.T) {
			q := `T | where Before == 1 | join (V | where Child == 2) on ` + tc.on + ` | where After == 3`
			for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), ExtractConditionsWithDeclarations(q), ExtractConditionsWithDeclarationsContext(context.Background(), q)} {
				if len(r.Errors) > 0 || len(r.Joins) != 1 {
					t.Fatalf("parse errors=%v joins=%+v", r.Errors, r.Joins)
				}
				j := r.Joins[0]
				if !reflect.DeepEqual(j.JoinFields, tc.common) || !reflect.DeepEqual(j.LeftFields, tc.left) || !reflect.DeepEqual(j.RightFields, tc.right) {
					t.Fatalf("keys=%v/%v/%v", j.JoinFields, j.LeftFields, j.RightFields)
				}
				if !reflect.DeepEqual(r.DataSources, []string{"T", "V"}) || j.Subsearch == nil || !reflect.DeepEqual(j.Subsearch.DataSources, []string{"V"}) {
					t.Fatalf("sources=%v child=%+v", r.DataSources, j.Subsearch)
				}
				if len(r.Conditions) != 2 || r.Conditions[0].Field != "Before" || r.Conditions[1].Field != "After" || len(j.Subsearch.Conditions) != 1 || j.Subsearch.Conditions[0].Field != "Child" {
					t.Fatal("lost scoped predicates")
				}
				for _, key := range append(append(append([]string{}, tc.common...), tc.left...), tc.right...) {
					if ClassifyFieldProvenance(r, key) != ProvenanceJoinKey {
						t.Fatalf("key provenance %q", key)
					}
				}
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q), AnalyzeQueryWithDeclarations(q), AnalyzeQueryWithDeclarationsContext(context.Background(), q)} {
				if len(r.Errors) > 0 || len(r.Joins) != 1 {
					t.Fatalf("semantic errors=%v", r.Errors)
				}
				j := r.Joins[0]
				if !reflect.DeepEqual(j.JoinFields, tc.common) || !reflect.DeepEqual(j.LeftFields, tc.left) || !reflect.DeepEqual(j.RightFields, tc.right) {
					t.Fatalf("semantic keys=%v/%v/%v", j.JoinFields, j.LeftFields, j.RightFields)
				}
			}
		})
	}
}

func TestQuotedJoinNativeGrammarAndBudgets(t *testing.T) {
	query := `T | join (V) on (['X X']) and ($left.['A A'] == $right.['B B'])`
	errors := &errorListener{}
	lexer := NewKQLLexer(antlr.NewInputStream(query))
	lexer.RemoveErrorListeners()
	lexer.AddErrorListener(errors)
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	parser.RemoveErrorListeners()
	parser.AddErrorListener(errors)
	tree := parser.Query()
	if len(errors.errors) > 0 {
		t.Fatal(errors.errors)
	}
	var condition IJoinConditionContext
	var find func(antlr.Tree)
	find = func(node antlr.Tree) {
		if c, ok := node.(IJoinConditionContext); ok {
			condition = c
		}
		for _, child := range node.GetChildren() {
			find(child)
		}
	}
	find(tree)
	keys, ok := collectJoinConditionKeys(condition, nil)
	if !ok || !reflect.DeepEqual(keys.common, []string{"X X"}) || !reflect.DeepEqual(keys.left, []string{"A A"}) || !reflect.DeepEqual(keys.right, []string{"B B"}) {
		t.Fatalf("native keys=%+v valid=%v", keys, ok)
	}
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
			if kind == "work" {
				normalizeJoinQuotedSelectorTrivia(query, budget, nil)
			} else {
				collectJoinConditionKeys(condition, budget)
			}
		})
	}
}

func TestQuotedJoinNestedOwnership(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_join_conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Queries []struct{ Query string } }
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Queries) != 1 {
		t.Fatal("missing nested reference query")
	}
	q := fixture.Queries[0].Query
	for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), ExtractConditionsWithDeclarations(q), ExtractConditionsWithDeclarationsContext(context.Background(), q)} {
		if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
			t.Fatalf("nested errors=%v", r.Errors)
		}
		outer := r.Joins[0]
		child := outer.Subsearch
		if !reflect.DeepEqual(outer.JoinFields, []string{"X X"}) || len(child.Joins) != 1 || !reflect.DeepEqual(child.Joins[0].LeftFields, []string{"A A"}) || !reflect.DeepEqual(child.Joins[0].RightFields, []string{"B B"}) {
			t.Fatalf("nested roles outer=%+v child=%+v", outer, child)
		}
		if !reflect.DeepEqual(r.DataSources, []string{"T", "V", "W"}) || !reflect.DeepEqual(child.DataSources, []string{"V", "W"}) || len(child.Joins[0].Subsearch.Conditions) != 1 {
			t.Fatalf("nested sources=%v", r.DataSources)
		}
	}
	for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q), AnalyzeQueryWithDeclarations(q), AnalyzeQueryWithDeclarationsContext(context.Background(), q)} {
		if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subquery == nil {
			t.Fatalf("nested semantic errors=%v", r.Errors)
		}
		outer := r.Joins[0]
		child := outer.Subquery
		if !reflect.DeepEqual(outer.JoinFields, []string{"X X"}) || len(child.Joins) != 1 || !reflect.DeepEqual(child.Joins[0].LeftFields, []string{"A A"}) || !reflect.DeepEqual(child.Joins[0].RightFields, []string{"B B"}) {
			t.Fatal("nested semantic roles lost")
		}
	}
}

func TestJoinQuotedTriviaPreservesOtherRegions(t *testing.T) {
	for _, q := range []string{`T | where bag.['A A'] == 'x'`, `T | where Message == "$left.['A A']"`, `T // $left.['A A']
 | where X == 1`} {
		if got := normalizeJoinQuotedSelectorTrivia(q, nil, nil); got != q {
			t.Fatalf("rewrote unrelated source: %q", got)
		}
	}
	// Quoted join keys cannot consume a following member access or scalar value.
	for _, on := range []string{`$left.['A A'] == $right.['B B'].Bad`, `$left.[1] == $right.['B B']`, `['']`, `[1]`} {
		q := `T | join (V) on ` + on
		r := ExtractConditions(q)
		if len(r.Errors) == 0 {
			t.Fatalf("unsupported quoted join certified: %s %+v", on, r)
		}
		for _, j := range r.Joins {
			if len(j.JoinFields)+len(j.LeftFields)+len(j.RightFields) != 0 {
				t.Fatalf("unsupported keys: %+v", j)
			}
		}
	}
}

func TestQuotedJoinCancellationIsAtomic(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q := `T | join(V) on ($left.['A A'] == $right.['B B'])`
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), ExtractConditionsWithDeclarationsContext(ctx, q)} {
		if len(r.Errors) == 0 || len(r.Joins) != 0 || len(r.DataSources) != 0 || r.Dataflow != nil {
			t.Fatalf("canceled extraction published metadata: %+v", r)
		}
	}
	for _, r := range []*SemanticQuery{AnalyzeQueryContext(ctx, q), AnalyzeQueryWithDeclarationsContext(ctx, q)} {
		if len(r.Errors) == 0 || len(r.Joins) != 0 || len(r.DataSources) != 0 || r.Dataflow != nil {
			t.Fatalf("canceled semantics published metadata: %+v", r)
		}
	}
}
