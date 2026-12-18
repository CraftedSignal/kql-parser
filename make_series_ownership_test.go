package kql

import (
	"context"
	"strings"
	"testing"
)

// The three independently expected corruptions were frozen by review R1/R2
// before repair. They exercise the real parser result and the private structural
// finalizer, which the public source-only Validate API cannot accept directly.
func TestMakeSeriesLineageOwnershipRejectsCorruption(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		mutate      func(*QueryDataflow, *DataflowStage, *FieldScope)
	}{
		{"opaque_downgrade", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G | where Series==1", func(_ *QueryDataflow, stage *DataflowStage, _ *FieldScope) { stage.Effect = "opaque" }},
		{"scope_pipeline", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G", func(_ *QueryDataflow, _ *DataflowStage, scope *FieldScope) { scope.Pipeline++ }},
		{"competing_owner", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G", func(flow *QueryDataflow, stage *DataflowStage, _ *FieldScope) {
			flow.Stages = append(flow.Stages, DataflowStage{ID: "competing-owner", Pipeline: stage.Pipeline, PipeStage: stage.PipeStage + 1, Command: "take", Source: "take 1", Effect: "retain", Inputs: append([]ScopeReference(nil), stage.Inputs...), OutputScopeID: stage.OutputScopeID})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions(tc.query)
			checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, "make-series Series=sum(V) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}})
			var stage *DataflowStage
			for i := range r.Dataflow.Stages {
				if r.Dataflow.Stages[i].Command == "make-series" {
					stage = &r.Dataflow.Stages[i]
					break
				}
			}
			var scope *FieldScope
			for i := range r.Dataflow.Scopes {
				if r.Dataflow.Scopes[i].ID == stage.OutputScopeID {
					scope = &r.Dataflow.Scopes[i]
					break
				}
			}
			if scope == nil {
				t.Fatal("public output scope prerequisite missing")
			}
			tc.mutate(r.Dataflow, stage, scope)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				v := recover()
				failure, ok := v.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("wanted controlled rejection of independent ownership corruption; got %T %v", v, v)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
