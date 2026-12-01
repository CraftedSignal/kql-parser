package kql

import (
	"context"
	"encoding/json"
	"testing"
)

// Inline project is part of find's syntax, unlike a piped project operator:
// https://learn.microsoft.com/en-us/kusto/query/find-operator.
func TestFindInlineProjectKeepsAuthoredStages(t *testing.T) {
	query := `find in (T) where A == 1 project A | where A == 2 | project A | where A == 3`
	for name, r := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 || r.Expression == nil || r.ExpressionIncomplete || len(r.ProjectedFields) != 2 || r.ProjectedFields[0] != "A" || r.ProjectedFields[1] != "A" {
				t.Fatalf("find semantics: %+v", r)
			}
			assertFindInlineProjectStages(t, r.Dataflow, r.Pipelines, r.Conditions)
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var round ParseResult
			if err = json.Unmarshal(raw, &round); err != nil {
				t.Fatal(err)
			}
			assertFindInlineProjectStages(t, round.Dataflow, round.Pipelines, round.Conditions)
		})
	}
	for name, r := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 || r.Expression == nil || r.ExpressionIncomplete || len(r.ProjectedFields) != 2 || r.ProjectedFields[0] != "A" || r.ProjectedFields[1] != "A" {
				t.Fatalf("find semantics: %+v", r)
			}
			assertFindInlineProjectStages(t, r.Dataflow, r.Pipelines, r.Conditions)
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var round SemanticQuery
			if err = json.Unmarshal(raw, &round); err != nil {
				t.Fatal(err)
			}
			assertFindInlineProjectStages(t, round.Dataflow, round.Pipelines, round.Conditions)
		})
	}
}

func assertFindInlineProjectStages(t *testing.T, flow *QueryDataflow, pipelines []Pipeline, conditions []Condition) {
	t.Helper()
	commands := []string{"find", "where", "project", "where"}
	if flow == nil || flow.Complete || len(flow.Stages) != 4 || len(pipelines) != 1 || pipelines[0].Operators != 4 {
		t.Fatalf("authored stage count: flow=%+v pipelines=%+v", flow, pipelines)
	}
	for i, stage := range flow.Stages {
		if stage.PipeStage != i || stage.Pipeline != 0 || stage.Command != commands[i] {
			t.Fatalf("stage%d: %+v", i, stage)
		}
	}
	if flow.Stages[0].Source != `find in (T) where A == 1 project A` || flow.Stages[0].Effect != "opaque" || len(flow.Stages[0].BindingIDs) > 0 {
		t.Fatalf("find provenance: %+v", flow.Stages[0])
	}
	if len(conditions) != 3 {
		t.Fatalf("conditions: %+v", conditions)
	}
	for i, stageIndex := range []int{0, 1, 3} {
		c, stage := conditions[i], flow.Stages[stageIndex]
		if c.Field != "A" || c.Value != []string{"1", "2", "3"}[i] || c.PipeStage != stageIndex || c.StageID != stage.ID || c.InputScopeID != stage.Inputs[0].ScopeID {
			t.Fatalf("condition ownership: %+v stage=%+v", c, stage)
		}
	}
	if conditions[1].FieldBinding == nil || conditions[1].FieldBinding.Kind != "unknown" {
		t.Fatalf("find output falsely resolved: %+v", conditions[1])
	}
}

func TestFindInlineProjectTriviaAndRealProjectControls(t *testing.T) {
	for _, query := range []string{
		`find in (T) where A == 1 project /* column */ A | where A == 2`,
		"find in (T) where A == 1\nproject A | where A == 2",
		"find in (T) where A == 1\tproject A | where A == 2",
		`find in (T) where A == 1 /* clause */ project A | where A == 2`,
		`find in (T) where A == "é" project A | where A == "project"`,
		`let Q = T; find in (Q) where A == 1 project A | where A == 2`,
	} {
		p, s := ExtractConditions(query), AnalyzeQuery(query)
		if len(p.Errors)+len(s.Errors) > 0 {
			t.Fatalf("valid find: errors=%v / %v", p.Errors, s.Errors)
		}
		for _, flow := range []*QueryDataflow{p.Dataflow, s.Dataflow} {
			if flow == nil || len(flow.Stages) != 2 || flow.Stages[0].Command != "find" || flow.Stages[0].PipeStage != 0 || flow.Stages[1].PipeStage != 1 {
				t.Fatalf("find trivia ordinals: %+v", flow)
			}
		}
		if len(p.Pipelines) != 1 || p.Pipelines[0].Operators != 2 || len(s.Pipelines) != 1 || s.Pipelines[0].Operators != 2 || len(p.Conditions) != 2 || len(s.Conditions) != 2 {
			t.Fatalf("find metadata: %+v / %+v", p, s)
		}
	}
	for _, tc := range []struct {
		query string
		count int
	}{
		{`find in (T) where A == 1 | project A | where A == 2`, 3},
		{`T | project A | where A == 2`, 2},
		{`['find'] | project A | where A == 2`, 2},
	} {
		p, s := ExtractConditions(tc.query), AnalyzeQuery(tc.query)
		if len(p.Errors)+len(s.Errors) > 0 {
			t.Fatalf("piped project: %v / %v", p.Errors, s.Errors)
		}
		for _, flow := range []*QueryDataflow{p.Dataflow, s.Dataflow} {
			if flow == nil || len(flow.Stages) != tc.count {
				t.Fatalf("real projection dropped: %+v", flow)
			}
			for i, stage := range flow.Stages {
				if stage.PipeStage != i {
					t.Fatalf("real projection shifted: %+v", stage)
				}
			}
		}
		if p.Pipelines[0].Operators != tc.count || s.Pipelines[0].Operators != tc.count {
			t.Fatal("real projection not counted")
		}
	}
}

func TestFindInlineProjectPreservesNestedInputScope(t *testing.T) {
	query := `find in ((T | where Local == 1)) where A == 1 project A | where A == 2`
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	if len(p.Errors)+len(s.Errors) > 0 || !p.ExpressionIncomplete || !s.ExpressionIncomplete || p.Expression != nil || s.Expression != nil {
		t.Fatalf("nested scope changed: %+v / %+v", p, s)
	}
	if len(p.Conditions) != 2 || len(s.Conditions) != 2 || p.Conditions[0].Field != "A" || p.Conditions[1].Field != "A" || s.Conditions[0].Field != "A" || s.Conditions[1].Field != "A" {
		t.Fatalf("input predicate leaked: %+v / %+v", p.Conditions, s.Conditions)
	}
	for _, flow := range []*QueryDataflow{p.Dataflow, s.Dataflow} {
		if flow == nil || flow.Complete || len(flow.Stages) != 2 || flow.Stages[0].PipeStage != 0 || flow.Stages[1].PipeStage != 1 {
			t.Fatalf("nested input ordinals: %+v", flow)
		}
	}
	// Nested find sources are still unsupported rather than reattributed to
	// the enclosing join or union's stage.
	for _, q := range []string{
		`T | join (find in (U) where A == 1 project A | where A == 2) on A`,
		`union (find in (T) where A == 1 project A | where A == 2), U`,
	} {
		p, s := ExtractConditions(q), AnalyzeQuery(q)
		if len(p.Errors) == 0 || len(s.Errors) == 0 {
			t.Fatalf("unsupported nested find silently accepted: %+v / %+v", p, s)
		}
	}
}

func TestFindInlineProjectMalformedAndLimits(t *testing.T) {
	for _, q := range []string{`find in (T) where A == 1 project`, `find in (T) where A == 1 project A,`, `find in (T) where A == 1 project A | where (`} {
		p, s := ExtractConditions(q), AnalyzeQuery(q)
		if len(p.Errors) == 0 || len(s.Errors) == 0 {
			t.Fatalf("malformed find undiagnosed: %+v / %+v", p, s)
		}
	}
	query := `find in (T) where A == 1 project A | where A == 2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if len(ExtractConditionsContext(ctx, query).Errors) == 0 || len(AnalyzeQueryContext(ctx, query).Errors) == 0 {
		t.Fatal("cancellation ignored")
	}
	for _, resource := range []string{"work", "tokens", "metadata", "output"} {
		limits := defaultParseLimits()
		switch resource {
		case "work":
			limits.maxWork = 1
		case "tokens":
			limits.maxTokens = 2
		case "metadata":
			limits.maxMetadataItems = 1
		case "output":
			limits.maxOutputItems = 1
		}
		p, s := extractConditionsContext(context.Background(), query, limits), analyzeQueryContext(context.Background(), query, limits)
		if len(p.Errors) == 0 || p.Dataflow != nil || len(p.Conditions) > 0 || p.Expression != nil || len(s.Errors) == 0 || s.Dataflow != nil || len(s.Conditions) > 0 || s.Expression != nil {
			t.Fatalf("%s abort leaked partial results: %+v / %+v", resource, p, s)
		}
	}
}
