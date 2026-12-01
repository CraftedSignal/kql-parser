package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/antlr4-go/antlr/v4"
)

func TestGroupedJoinConditionMetadata(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_join_conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Condition           string
			Keys                bool
			Syntax              bool
			Diagnostics         []string
			Common, Left, Right []string
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		if !tc.Keys {
			continue
		}
		condition := tc.Condition
		t.Run(condition, func(t *testing.T) {
			q := `T | where Before == 1 | join kind=inner (V | where Child == 2) on ` + condition + ` | where After == 3`
			fields, left, right := tc.Common, tc.Left, tc.Right
			if len(fields) == 0 {
				fields = nil
			}
			if len(left) == 0 {
				left = nil
			}
			if len(right) == 0 {
				right = nil
			}

			extracts := map[string]*ParseResult{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q), "declarations": ExtractConditionsWithDeclarations(q), "declarationsContext": ExtractConditionsWithDeclarationsContext(context.Background(), q)}
			for name, r := range extracts {
				if len(r.Errors) > 0 || len(r.Joins) != 1 {
					t.Fatalf("%s errors=%v joins=%d", name, r.Errors, len(r.Joins))
				}
				j := r.Joins[0]
				if !reflect.DeepEqual(j.JoinFields, fields) || !reflect.DeepEqual(j.LeftFields, left) || !reflect.DeepEqual(j.RightFields, right) {
					t.Fatalf("%s keys=%v/%v/%v", name, j.JoinFields, j.LeftFields, j.RightFields)
				}
				if !reflect.DeepEqual(r.DataSources, []string{"T", "V"}) || j.Subsearch == nil || !reflect.DeepEqual(j.Subsearch.DataSources, []string{"V"}) {
					t.Fatalf("%s sources=%v child=%+v", name, r.DataSources, j.Subsearch)
				}
				if len(r.Conditions) != 2 || r.Conditions[0].Field != "Before" || r.Conditions[1].Field != "After" || len(j.Subsearch.Conditions) != 1 || j.Subsearch.Conditions[0].Field != "Child" {
					t.Fatalf("%s predicates=%+v child=%+v", name, r.Conditions, j.Subsearch)
				}
			}
			semantics := map[string]*SemanticQuery{"semantic": AnalyzeQuery(q), "context": AnalyzeQueryContext(context.Background(), q), "declarations": AnalyzeQueryWithDeclarations(q), "declarationsContext": AnalyzeQueryWithDeclarationsContext(context.Background(), q)}
			for name, r := range semantics {
				if len(r.Errors) > 0 || len(r.Joins) != 1 {
					t.Fatalf("%s errors=%v joins=%d", name, r.Errors, len(r.Joins))
				}
				j := r.Joins[0]
				if !reflect.DeepEqual(j.JoinFields, fields) || !reflect.DeepEqual(j.LeftFields, left) || !reflect.DeepEqual(j.RightFields, right) {
					t.Fatalf("%s keys=%v/%v/%v", name, j.JoinFields, j.LeftFields, j.RightFields)
				}
				if !reflect.DeepEqual(r.DataSources, []string{"T", "V"}) || j.Subquery == nil || !reflect.DeepEqual(j.Subquery.DataSources, []string{"V"}) {
					t.Fatalf("%s sources=%v", name, r.DataSources)
				}
			}
		})
	}
}

func TestGroupedJoinConditionRejectsUnsupportedMetadata(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_join_conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Condition   string
			Keys        bool
			Syntax      bool
			Diagnostics []string
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		if tc.Keys {
			continue
		}
		t.Run(tc.Condition, func(t *testing.T) {
			q := `T | join (V | where Child == 2) on ` + tc.Condition + ` | where After == 3`
			for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), ExtractConditionsWithDeclarations(q), ExtractConditionsWithDeclarationsContext(context.Background(), q)} {
				if len(r.Errors) == 0 {
					t.Fatal("unsupported join certified without diagnostic")
				}
				for _, j := range r.Joins {
					if len(j.JoinFields)+len(j.LeftFields)+len(j.RightFields) != 0 {
						t.Fatalf("unsupported keys %+v", j)
					}
				}
				if ClassifyFieldProvenance(r, "X") != ProvenanceAmbiguous {
					t.Fatal("unsupported join certified provenance")
				}
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q), AnalyzeQueryWithDeclarations(q), AnalyzeQueryWithDeclarationsContext(context.Background(), q)} {
				if len(r.Errors) == 0 {
					t.Fatal("unsupported semantic join certified")
				}
				for _, j := range r.Joins {
					if len(j.JoinFields)+len(j.LeftFields)+len(j.RightFields) != 0 {
						t.Fatalf("unsupported semantic keys %+v", j)
					}
				}
			}
		})
	}
}

func TestGroupedJoinConditionBudgets(t *testing.T) {
	q := `T | join (V) on (($left.A == $right.B) and ($left.C == $right.D))`
	// Build a native tree without spending the budget under test, then require
	// the new recursive traversal to account for its own work and retained keys.
	lexer := NewKQLLexer(antlr.NewInputStream(q))
	parser := NewKQLParser(antlr.NewCommonTokenStream(lexer, antlr.TokenDefaultChannel))
	tree := parser.Query()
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
	if condition == nil {
		t.Fatal("missing join condition")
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
			collectJoinConditionKeys(condition, budget)
		})
	}
}

func TestGroupedJoinKeysSurviveUnrelatedRecovery(t *testing.T) {
	q := `T | join (V) on ($left.A == $right.B) | where Broken ==`
	for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q), ExtractConditionsWithDeclarations(q), ExtractConditionsWithDeclarationsContext(context.Background(), q)} {
		if len(r.Errors) == 0 || len(r.Joins) != 1 || !reflect.DeepEqual(r.Joins[0].LeftFields, []string{"A"}) || !reflect.DeepEqual(r.Joins[0].RightFields, []string{"B"}) {
			t.Fatalf("valid join keys erased by later recovery: %+v", r)
		}
	}
}
