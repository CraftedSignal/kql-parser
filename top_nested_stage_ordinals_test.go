package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Microsoft separates hierarchy clauses with commas, but independent operators
// with pipes: https://learn.microsoft.com/en-us/kusto/query/top-nested-operator.
func TestTopNestedAuthoredPipeStages(t *testing.T) {
	first := `top-nested 2 of A by count()`
	second := `top-nested 1 of A by count()`
	query := `T | ` + first + ` | ` + second + ` | where A == "x"`
	for name, r := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 {
				t.Fatal(r.Errors)
			}
			assertTopNestedPipeStages(t, r.Dataflow, r.Pipelines, r.Conditions, []string{first, second, `where A == "x"`})
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var round ParseResult
			if err = json.Unmarshal(raw, &round); err != nil {
				t.Fatal(err)
			}
			assertTopNestedPipeStages(t, round.Dataflow, round.Pipelines, round.Conditions, []string{first, second, `where A == "x"`})
			if len(r.Aggregations) > 0 {
				t.Fatal("synthetic summarize leaked aggregate metadata")
			}
		})
	}
	for name, r := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 {
				t.Fatal(r.Errors)
			}
			assertTopNestedPipeStages(t, r.Dataflow, r.Pipelines, r.Conditions, []string{first, second, `where A == "x"`})
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var round SemanticQuery
			if err = json.Unmarshal(raw, &round); err != nil {
				t.Fatal(err)
			}
			assertTopNestedPipeStages(t, round.Dataflow, round.Pipelines, round.Conditions, []string{first, second, `where A == "x"`})
		})
	}
}

func assertTopNestedPipeStages(t *testing.T, flow *QueryDataflow, pipelines []Pipeline, conditions []Condition, sources []string) {
	t.Helper()
	if flow == nil || flow.Complete || len(flow.Stages) != len(sources) || len(pipelines) != 1 || pipelines[0].Operators != len(sources) {
		t.Fatalf("authored stage count: flow=%+v pipelines=%+v", flow, pipelines)
	}
	for i, stage := range flow.Stages {
		if stage.PipeStage != i || stage.Pipeline != 0 || stage.Source != sources[i] {
			t.Fatalf("stage%d: %+v", i, stage)
		}
		if i < len(sources)-1 && (stage.Command != "top-nested" || stage.Effect != "opaque" || len(stage.BindingIDs) > 0) {
			t.Fatalf("unmodeled output claimed: %+v", stage)
		}
		if i > 0 && (len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID != flow.Stages[i-1].OutputScopeID) {
			t.Fatalf("stage chain: %+v", stage)
		}
	}
	last := flow.Stages[len(flow.Stages)-1]
	if len(conditions) != 1 || conditions[0].PipeStage != last.PipeStage || conditions[0].StageID != last.ID || conditions[0].InputScopeID != last.Inputs[0].ScopeID || conditions[0].FieldBinding == nil || conditions[0].FieldBinding.Kind != "unknown" {
		t.Fatalf("filter ownership: %+v", conditions)
	}
}

func TestTopNestedCommaAndLexicalStageBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, first, second string }{
		{"comma hierarchy", `top-nested 2 of A by count(), top-nested 1 of B by count()`, `top-nested 1 of A by count()`},
		{"literal delimiters", `top-nested 2 of A=strcat(Name,"| top-nested 1 of (") by count()`, `top-nested 1 of A by count()`},
		{"verbatim Unicode", `top-nested 2 of A=strcat(Name,@"é|(" ) by count()`, `top-nested 1 of A by count()`},
		{"block trivia", `top-nested 2 of A by count() /* | top-nested ) */`, `top-nested 1 of A by count()`},
		{"line trivia", "top-nested 2 of A by count() // | top-nested ) ignored\n", `top-nested 1 of A by count()`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := `T | ` + tc.first + ` | ` + tc.second + ` | where A == "x"`
			p, s := ExtractConditions(q), AnalyzeQuery(q)
			if len(p.Errors)+len(s.Errors) > 0 {
				t.Fatalf("diagnostics: %v / %v", p.Errors, s.Errors)
			}
			// Source ownership trims trailing whitespace independently of the rewrite.
			sources := []string{strings.TrimSpace(tc.first), tc.second, `where A == "x"`}
			assertTopNestedPipeStages(t, p.Dataflow, p.Pipelines, p.Conditions, sources)
			assertTopNestedPipeStages(t, s.Dataflow, s.Pipelines, s.Conditions, sources)
		})
	}
	comma := `T | top-nested 2 of A by count(), top-nested 1 of B by count() | where A == "x"`
	for _, flow := range []*QueryDataflow{ExtractConditions(comma).Dataflow, AnalyzeQuery(comma).Dataflow} {
		if flow == nil || len(flow.Stages) != 2 || flow.Stages[0].PipeStage != 0 || flow.Stages[1].PipeStage != 1 {
			t.Fatalf("comma hierarchy split: %+v", flow)
		}
	}
}

func TestTopNestedPipeStagesInNestedOwners(t *testing.T) {
	body := `U | top-nested 2 of A by count() | top-nested 1 of A by count() | where A == "x"`
	sources := []string{`top-nested 2 of A by count()`, `top-nested 1 of A by count()`, `where A == "x"`}
	q := `T | join (` + body + `) on A | where A == "y"`
	p, s := ExtractConditions(q), AnalyzeQuery(q)
	if len(p.Errors)+len(s.Errors) > 0 || len(p.Joins) != 1 || p.Joins[0].Subsearch == nil || len(s.Joins) != 1 || s.Joins[0].Subquery == nil {
		t.Fatalf("join owners: %+v / %+v", p, s)
	}
	pc, sc := p.Joins[0].Subsearch, s.Joins[0].Subquery
	assertTopNestedPipeStages(t, pc.Dataflow, pc.Pipelines, pc.Conditions, sources)
	assertTopNestedPipeStages(t, sc.Dataflow, sc.Pipelines, sc.Conditions, sources)
	// The terminal parenthesis belongs to the join, even without a child filter.
	terminal := `T | join (U | top-nested 2 of A by count() | top-nested 1 of A by count()) on A`
	tp, ts := ExtractConditions(terminal), AnalyzeQuery(terminal)
	if len(tp.Errors)+len(ts.Errors) > 0 || len(tp.Joins) != 1 || tp.Joins[0].Subsearch == nil || len(ts.Joins) != 1 || ts.Joins[0].Subquery == nil {
		t.Fatalf("terminal child: %+v / %+v", tp, ts)
	}
	for _, flow := range []*QueryDataflow{tp.Joins[0].Subsearch.Dataflow, ts.Joins[0].Subquery.Dataflow} {
		if flow == nil || len(flow.Stages) != 2 || flow.Stages[1].PipeStage != 1 || flow.Stages[1].Command != "top-nested" {
			t.Fatalf("terminal ordinals: %+v", flow)
		}
	}
	union := `union (` + body + `), V | where A == "y"`
	up, us := ExtractConditions(union), AnalyzeQuery(union)
	if len(up.Errors)+len(us.Errors) > 0 {
		t.Fatalf("union errors: %v / %v", up.Errors, us.Errors)
	}
	for _, flow := range []*QueryDataflow{up.Dataflow, us.Dataflow} {
		if flow == nil || len(flow.Stages) != 5 {
			t.Fatalf("union stage inventory: %+v", flow)
		}
		child := flow.Stages[1:4]
		for i, stage := range child {
			if stage.Pipeline != 1 || stage.PipeStage != i || stage.Source != sources[i] {
				t.Fatalf("union child stage: %+v", stage)
			}
		}
	}
	if len(up.Pipelines) != 3 || up.Pipelines[1].Operators != 3 || len(us.Pipelines) != 3 || us.Pipelines[1].Operators != 3 {
		t.Fatalf("union pipeline counts: %+v / %+v", up.Pipelines, us.Pipelines)
	}
	for _, prefix := range []string{`let Q = U; `, `let Unused = U | top-nested 2 of B by count(); let Q = U; `} {
		q := prefix + `Q | top-nested 2 of A by count() | top-nested 1 of A by count() | where A == "x"`
		p, s := ExtractConditions(q), AnalyzeQuery(q)
		if len(p.Errors)+len(s.Errors) > 0 {
			t.Fatalf("let errors: %v / %v", p.Errors, s.Errors)
		}
		assertTopNestedPipeStages(t, p.Dataflow, p.Pipelines, p.Conditions, sources)
		assertTopNestedPipeStages(t, s.Dataflow, s.Pipelines, s.Conditions, sources)
	}
}

func TestTopNestedPipedMalformedAndResourceBounds(t *testing.T) {
	for _, tail := range []string{`top-nested 1 of A by count(`, `top-nested 1 of A=strcat(Name,"unterminated) by count()`} {
		q := `T | top-nested 2 of A by count() | ` + tail + ` | where A == "x"`
		p, s := ExtractConditions(q), AnalyzeQuery(q)
		if len(p.Errors) == 0 && !p.ExpressionIncomplete || len(s.Errors) == 0 && !s.ExpressionIncomplete {
			t.Fatalf("malformed falsely complete: %+v / %+v", p, s)
		}
	}
	q := `T | top-nested 2 of A by count() | top-nested 1 of A by count() | where A == "x"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if len(ExtractConditionsContext(ctx, q).Errors) == 0 || len(AnalyzeQueryContext(ctx, q).Errors) == 0 {
		t.Fatal("cancellation ignored")
	}
	for _, resource := range []string{"work", "output", "tokens", "nesting"} {
		limits := defaultParseLimits()
		switch resource {
		case "work":
			limits.maxWork = 1
		case "output":
			limits.maxOutputItems = 1
		case "tokens":
			limits.maxTokens = 2
		case "nesting":
			limits.maxNestingDepth = 0
		}
		p, s := extractConditionsContext(context.Background(), q, limits), analyzeQueryContext(context.Background(), q, limits)
		if len(p.Errors) == 0 || p.Expression != nil || p.Dataflow != nil || len(p.Conditions) > 0 || len(s.Errors) == 0 || s.Expression != nil || s.Dataflow != nil || len(s.Conditions) > 0 {
			t.Fatalf("%s failure leaked output: %+v / %+v", resource, p, s)
		}
	}
}

func TestTopNestedRepeatedStagesStayWithinDefaultBudget(t *testing.T) {
	const count = 100
	query := `T` + strings.Repeat(` | top-nested 2 of A by count()`, count) + ` | where A == "x"`
	for name, r := range map[string]*ParseResult{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 || r.Dataflow == nil || len(r.Dataflow.Stages) != count+1 || len(r.Pipelines) != 1 || r.Pipelines[0].Operators != count+1 || len(r.Conditions) != 1 || r.Conditions[0].PipeStage != count {
				t.Fatalf("bounded repeated pipeline: errors=%v pipelines=%+v", r.Errors, r.Pipelines)
			}
			for i, stage := range r.Dataflow.Stages {
				if stage.PipeStage != i {
					t.Fatalf("stage%d: %+v", i, stage)
				}
			}
		})
	}
	for name, r := range map[string]*SemanticQuery{"analyze": AnalyzeQuery(query), "context": AnalyzeQueryContext(context.Background(), query)} {
		t.Run(name, func(t *testing.T) {
			if len(r.Errors) > 0 || r.Dataflow == nil || len(r.Dataflow.Stages) != count+1 || len(r.Pipelines) != 1 || r.Pipelines[0].Operators != count+1 || len(r.Conditions) != 1 || r.Conditions[0].PipeStage != count {
				t.Fatalf("bounded repeated pipeline: errors=%v pipelines=%+v", r.Errors, r.Pipelines)
			}
		})
	}
}
