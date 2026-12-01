package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Microsoft specifies mv-apply as one tabular pipeline operator, whose
// subquery acts within each expanded row:
// https://learn.microsoft.com/en-us/kusto/query/mv-apply-operator
func TestMvApplyRetainsAuthoredStages(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		commands    []string
		whereStages []int
		whereFields []string
		incomplete  bool
	}{
		{"projection body", `T | mv-apply x=Arr on (project x) | where x > 1`, []string{"mv-apply", "where"}, []int{1}, []string{"x"}, false},
		{"filtered body", `T | where A==1 | mv-apply x=Arr on (where x > 1) | where x > 2`, []string{"where", "mv-apply", "where"}, []int{0, 2}, []string{"A", "x"}, true},
		{"multiple stages", `T | project Old=Arr | mv-apply x=Old on (project x) | extend n=x | mv-apply y=Arr on (project y) | where n>1`, []string{"project", "mv-apply", "extend", "mv-apply", "where"}, []int{4}, []string{"n"}, false},
		{"authored take", `T | mv-apply x=Arr on (project x) | take 5 | where x>1`, []string{"mv-apply", "take", "where"}, []int{2}, []string{"x"}, false},
		{"unicode source", `T | extend label="雪" | mv-apply x=Arr on (project x) | where x>1`, []string{"extend", "mv-apply", "where"}, []int{2}, []string{"x"}, false},
		{"trailing block comment", `T | where A==1 | mv-apply x=Arr on (take 1) /* trailing */ | where B==2`, []string{"where", "mv-apply", "where"}, []int{0, 2}, []string{"A", "B"}, false},
		{"trailing line comment", "T | where A==1 | mv-apply x=Arr on (take 1) // trailing\n| where B==2", []string{"where", "mv-apply", "where"}, []int{0, 2}, []string{"A", "B"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, result := range map[string]any{"extract": ExtractConditions(tc.query), "extract context": ExtractConditionsContext(context.Background(), tc.query), "analyze": AnalyzeQuery(tc.query), "analyze context": AnalyzeQueryContext(context.Background(), tc.query)} {
				data, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Dataflow             *QueryDataflow `json:"dataflow"`
					Conditions           []Condition    `json:"conditions"`
					Pipelines            []Pipeline     `json:"pipelines"`
					Commands             []string       `json:"commands"`
					Errors               []string       `json:"errors"`
					ExpressionIncomplete bool           `json:"expression_incomplete"`
				}
				if err := json.Unmarshal(data, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) > 0 || view.Dataflow == nil || len(view.Pipelines) != 1 || view.Pipelines[0].Operators != len(tc.commands) || len(view.Dataflow.Stages) != len(tc.commands) || view.ExpressionIncomplete != tc.incomplete {
					t.Fatalf("%s: %s", api, data)
				}
				assertNoSyntheticTake(t, view.Commands, view.Pipelines, view.Dataflow)
				for i, command := range tc.commands {
					stage := view.Dataflow.Stages[i]
					if stage.Command != command || stage.PipeStage != i || stage.Pipeline != 0 {
						t.Errorf("%s stage %d: %+v", api, i, stage)
					}
					if command == "mv-apply" && (stage.Effect != "opaque" || !strings.HasPrefix(stage.Source, "mv-apply ") || strings.Contains(stage.Source, "take 0")) {
						t.Errorf("%s synthetic or non-opaque stage: %+v", api, stage)
					}
				}
				if len(view.Conditions) != len(tc.whereStages) {
					t.Fatalf("%s unexpected conditions: %+v", api, view.Conditions)
				}
				for i, pos := range tc.whereStages {
					c := view.Conditions[i]
					if c.Field != tc.whereFields[i] || c.PipeStage != pos || c.StageID != view.Dataflow.Stages[pos].ID {
						t.Errorf("%s predicate %d: %+v", api, i, c)
					}
				}
			}
		})
	}
}

func TestMvApplyStageNestedOwnership(t *testing.T) {
	query := `T | join kind=inner (U | mv-apply x=Arr on (where x>1) | where B==2) on id | where C==3`
	check := func(flow, child *QueryDataflow, outer, inner []Condition) {
		t.Helper()
		if flow == nil || child == nil || len(flow.Stages) != 2 || len(child.Stages) != 2 || len(outer) != 1 || len(inner) != 1 {
			t.Fatalf("missing parent/child graph: parent=%+v child=%+v outer=%+v inner=%+v", flow, child, outer, inner)
		}
		if flow.Stages[0].Command != "join" || flow.Stages[0].PipeStage != 0 || flow.Stages[1].Command != "where" || flow.Stages[1].PipeStage != 3 || outer[0].StageID != flow.Stages[1].ID || outer[0].PipeStage != 3 || outer[0].Field != "C" {
			t.Fatalf("outer ownership: %+v / %+v", flow.Stages, outer)
		}
		if child.Stages[0].Command != "mv-apply" || child.Stages[0].PipeStage != 0 || child.Stages[1].Command != "where" || child.Stages[1].PipeStage != 1 || inner[0].StageID != child.Stages[1].ID || inner[0].PipeStage != 1 || inner[0].Field != "B" {
			t.Fatalf("child ownership: %+v / %+v", child.Stages, inner)
		}
		if child.Complete || child.Stages[0].Effect != "opaque" || !strings.Contains(child.Stages[0].Source, "where x>1") {
			t.Fatalf("child source/effect lost: %+v", child)
		}
	}
	for name, parsed := range map[string]*ParseResult{"extract": ExtractConditions(query), "extract context": ExtractConditionsContext(context.Background(), query)} {
		if len(parsed.Errors) > 0 || len(parsed.Joins) != 1 || parsed.Joins[0].Subsearch == nil {
			t.Fatalf("%s: %+v", name, parsed)
		}
		check(parsed.Dataflow, parsed.Joins[0].Subsearch.Dataflow, parsed.Conditions, parsed.Joins[0].Subsearch.Conditions)
	}
	for name, parsed := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query)} {
		if len(parsed.Errors) > 0 || len(parsed.Joins) != 1 || parsed.Joins[0].Subquery == nil {
			t.Fatalf("%s: %+v", name, parsed)
		}
		check(parsed.Dataflow, parsed.Joins[0].Subquery.Dataflow, parsed.Conditions, parsed.Joins[0].Subquery.Conditions)
	}
}

func TestMvApplyStageDoesNotPromoteOtherScopes(t *testing.T) {
	for _, tc := range []struct {
		query      string
		count      int
		incomplete bool
	}{
		{`let A = T | mv-apply x=Arr on (where x>1); B | where Y==2`, 1, false},
		{`T | extend a="| mv-apply x on (where a>1)" | where Y==2`, 2, false},
		{"T | mv-apply x=Arr on (where x == \")\" // )\n) | where Y==2", 2, true},
		{`T | mv-apply x=Arr on (mv-apply y=x on (where y>1)) | where Y==2`, 2, true},
		{`T | mv-apply x=Arr on (extend z=toscalar(U | where X>1 | count)) | where Y==2`, 2, false},
	} {
		for name, p := range map[string]*ParseResult{"extract": ExtractConditions(tc.query), "extract context": ExtractConditionsContext(context.Background(), tc.query)} {
			if len(p.Errors) > 0 || p.Dataflow == nil || len(p.Dataflow.Stages) != tc.count || p.ExpressionIncomplete != tc.incomplete || len(p.Conditions) != 1 || p.Conditions[0].Field != "Y" {
				t.Errorf("%s %q: %+v", name, tc.query, p)
			}
		}
		for name, p := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(tc.query), "analyze context": AnalyzeQueryContext(context.Background(), tc.query)} {
			if len(p.Errors) > 0 || p.Dataflow == nil || len(p.Dataflow.Stages) != tc.count || p.ExpressionIncomplete != tc.incomplete || len(p.Conditions) != 1 || p.Conditions[0].Field != "Y" {
				t.Errorf("%s %q: %+v", name, tc.query, p)
			}
		}
	}
}

func TestMvApplyStageMalformedAndLimits(t *testing.T) {
	query := `T | mv-apply x=Arr on (where x>1 | where x>2`
	if p, s := ExtractConditions(query), AnalyzeQuery(query); len(p.Errors) == 0 || len(s.Errors) == 0 {
		t.Fatalf("unbalanced body accepted: %+v / %+v", p, s)
	}
	query = `T | mv-apply x=Arr on (where x>1) | where x>2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p, s := ExtractConditionsContext(ctx, query), AnalyzeQueryContext(ctx, query); len(p.Errors) == 0 || len(s.Errors) == 0 || len(p.Conditions) != 0 || len(s.Conditions) != 0 {
		t.Fatalf("cancellation exposed partial output: %+v / %+v", p, s)
	}
	for name, set := range map[string]func(*parseLimits){
		"work":   func(l *parseLimits) { l.maxWork = 200 },
		"tokens": func(l *parseLimits) { l.maxTokens = 2 },
		"output": func(l *parseLimits) { l.maxOutputItems = 0 },
	} {
		limits := defaultParseLimits()
		set(&limits)
		if p, s := extractConditionsContext(context.Background(), query, limits), analyzeQueryContext(context.Background(), query, limits); len(p.Errors) == 0 || len(s.Errors) == 0 || len(p.Conditions) != 0 || len(s.Conditions) != 0 {
			t.Fatalf("%s limit exposed partial output: %+v / %+v", name, p, s)
		}
	}
}

func TestMvApplyStageInUnionKeepsBranchOwnership(t *testing.T) {
	query := `union (T | mv-apply x=Arr on (where x>1) | where A==1), (U | where B==2) | where C==3`
	for name, result := range map[string]any{"extract": ExtractConditions(query), "analyze": AnalyzeQuery(query)} {
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Dataflow             *QueryDataflow `json:"dataflow"`
			Conditions           []Condition    `json:"conditions"`
			Pipelines            []Pipeline     `json:"pipelines"`
			Errors               []string       `json:"errors"`
			ExpressionIncomplete bool           `json:"expression_incomplete"`
		}
		if err = json.Unmarshal(data, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) > 0 || !view.ExpressionIncomplete || view.Dataflow == nil || len(view.Dataflow.Stages) != 5 || len(view.Pipelines) != 3 || view.Pipelines[1].Operators != 2 || len(view.Conditions) != 3 {
			t.Fatalf("%s: %s", name, data)
		}
		mv := view.Dataflow.Stages[1]
		if mv.Command != "mv-apply" || mv.Pipeline != 1 || mv.PipeStage != 0 || mv.Effect != "opaque" {
			t.Fatalf("%s: %+v", name, mv)
		}
		for i, want := range []struct {
			field                    string
			stage, pipeline, ordinal int
		}{{"A", 2, 1, 1}, {"B", 3, 2, 2}, {"C", 4, 0, 4}} {
			c := view.Conditions[i]
			if c.Field != want.field || c.Pipeline != want.pipeline || c.PipeStage != want.ordinal || c.StageID != view.Dataflow.Stages[want.stage].ID {
				t.Errorf("%s condition %d: %+v", name, i, c)
			}
		}
	}
}
