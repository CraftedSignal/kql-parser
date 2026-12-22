package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// C1-C5 expectations were frozen before this test source and implementation.
// This file drives real public APIs; typed JSON is compared with authored roles,
// never merely with the original DTO or the other API's output.
type countSpecObservation struct {
	name string
	root makeSeriesPublicView
	body *makeSeriesPublicView
}

func countSpecPublicViews(t *testing.T, query string) []countSpecObservation {
	t.Helper()
	var observations []countSpecObservation
	parse := func(name string, r *ParseResult) {
		value := countSpecObservation{name: name, root: makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}}
		if r.BindingGraph != nil && len(r.BindingGraph.Invocations) == 1 && r.BindingGraph.Invocations[0].Body != nil {
			b := r.BindingGraph.Invocations[0].Body
			value.body = &makeSeriesPublicView{b.Errors, b.Dataflow, b.Conditions, b.Aggregations}
		}
		observations = append(observations, value)
	}
	semantic := func(name string, r *SemanticQuery) {
		value := countSpecObservation{name: name, root: makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}}
		if r.BindingGraph != nil && len(r.BindingGraph.Invocations) == 1 && r.BindingGraph.Invocations[0].Body != nil {
			b := r.BindingGraph.Invocations[0].Body
			value.body = &makeSeriesPublicView{b.Errors, b.Dataflow, b.Conditions, b.Aggregations}
		}
		observations = append(observations, value)
	}
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	parse("extract-dto", p)
	semantic("semantic-dto", s)
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	countSpecNoInventedStageSpan(t, raw)
	var pj ParseResult
	if err = json.Unmarshal(raw, &pj); err != nil {
		t.Fatal(err)
	}
	parse("extract-json", &pj)
	raw, err = json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	countSpecNoInventedStageSpan(t, raw)
	var sj SemanticQuery
	if err = json.Unmarshal(raw, &sj); err != nil {
		t.Fatal(err)
	}
	semantic("semantic-json", &sj)
	return observations
}

func countSpecNoInventedStageSpan(t *testing.T, raw []byte) {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			if v["command"] == "make-series" {
				if _, exists := v["source_span"]; exists {
					t.Fatal("make-series JSON invented public stage source_span")
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(value)
}

func countSpecStageScope(t *testing.T, flow *QueryDataflow) (*DataflowStage, *FieldScope) {
	t.Helper()
	if flow == nil {
		t.Fatal("missing dataflow")
	}
	var stage *DataflowStage
	for i := range flow.Stages {
		if flow.Stages[i].Command == "make-series" {
			if stage != nil {
				t.Fatal("fixture unexpectedly has multiple make-series stages")
			}
			stage = &flow.Stages[i]
		}
	}
	if stage == nil {
		t.Fatal("missing make-series stage")
	}
	for i := range flow.Scopes {
		if flow.Scopes[i].ID == stage.OutputScopeID {
			return stage, &flow.Scopes[i]
		}
	}
	t.Fatal("make-series output scope missing")
	return nil, nil
}

func countSpecRepresented(t *testing.T, v makeSeriesPublicView, source string, outputs []makeSeriesExpectedOutput) DataflowStage {
	t.Helper()
	stage := checkMakeSeriesPublic(t, v, source, outputs)
	_, scope := countSpecStageScope(t, v.flow)
	if stage.Inputs[0].ScopeID == "" || scope.Pipeline != stage.Pipeline {
		t.Fatalf("actual upstream/owning pipeline lost: %+v %+v", stage, scope)
	}
	owners := 0
	for _, s := range v.flow.Stages {
		if s.OutputScopeID == stage.OutputScopeID {
			owners++
		}
	}
	if owners != 1 {
		t.Fatalf("output scope has %d stage owners", owners)
	}
	return stage
}

func countSpecOpaque(t *testing.T, v makeSeriesPublicView) {
	t.Helper()
	if len(v.errors) != 0 {
		t.Fatalf("accepted opaque fixture had prerequisite parse error: %v", v.errors)
	}
	if v.flow == nil || v.flow.Complete {
		t.Fatalf("unsupported output certified: %+v", v.flow)
	}
	stage, scope := countSpecStageScope(t, v.flow)
	if stage.Effect != "opaque" || scope.Mode != "opaque" || len(stage.BindingIDs) != 0 || len(scope.BindingIDs) != 0 {
		t.Fatalf("partial opaque inventory: %+v %+v", stage, scope)
	}
	for _, b := range v.flow.Bindings {
		if b.StageID == stage.ID {
			t.Fatalf("residual opaque output: %+v", b)
		}
	}
	found := false
	for _, d := range v.flow.Diagnostics {
		if d.StageID == stage.ID && d.Code == "unsupported_stage_dataflow" {
			found = true
		}
	}
	if !found {
		t.Fatalf("opaque fixture lacks owned unsupported-stage diagnostic: %+v", v.flow.Diagnostics)
	}
}

func TestMakeSeriesCountLineagePublicAndJSON(t *testing.T) {
	for _, tc := range []struct {
		name, query, source string
		outputs             []makeSeriesExpectedOutput
	}{
		{"main", "T | make-series Series=count() on TS step 1h by GroupAlias=G", "make-series Series=count() on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}},
		{"no_group", "T | make-series Series=count() on TS step 1h", "make-series Series=count() on TS step 1h", []makeSeriesExpectedOutput{{"Series", "count()"}, {"TS", "TS"}}},
		{"renamed", "T | make-series Total=count() on Time step 2h by Department=Dept", "make-series Total=count() on Time step 2h by Department=Dept", []makeSeriesExpectedOutput{{"Department", "Dept"}, {"Total", "count()"}, {"Time", "Time"}}},
		{"trivia", "T | make-series Series=count( /* empty */ ) on TS step 1h by GroupAlias=G", "make-series Series=count( /* empty */ ) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count( /* empty */ )"}, {"TS", "TS"}}},
		{"closed_upstream", "T | project TS,G | make-series Series=count() on TS step 1h by GroupAlias=G", "make-series Series=count() on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}},
		{"count_ignores_unrelated_sum", "let sum=(x:long){x}; T | make-series Series=count() on TS step 1h by GroupAlias=G", "make-series Series=count() on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}},
		{"sum_ignores_unrelated_count", "let ['count']=(){1}; T | make-series Series=sum(V) on TS step 1h by GroupAlias=G", "make-series Series=sum(V) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, o := range countSpecPublicViews(t, tc.query) {
				t.Run(o.name, func(t *testing.T) {
					stage := countSpecRepresented(t, o.root, tc.source, tc.outputs)
					if tc.name == "closed_upstream" {
						projectFound := false
						for _, upstream := range o.root.flow.Stages {
							if upstream.Command == "project" {
								projectFound = true
								if upstream.OutputScopeID != stage.Inputs[0].ScopeID {
									t.Fatalf("count read wrong immediate upstream rowset: project=%+v count=%+v", upstream, stage)
								}
							}
						}
						if !projectFound {
							t.Fatal("closed-upstream project prerequisite missing")
						}
					}
				})
			}
		})
	}
}

func TestMakeSeriesCountLineageDownstreamAndJSON(t *testing.T) {
	source := "make-series Series=count() on TS step 1h by GroupAlias=G"
	outputs := []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}}
	for i, field := range []string{"GroupAlias", "Series", "TS"} {
		t.Run(field, func(t *testing.T) {
			for _, o := range countSpecPublicViews(t, "T | "+source+" | where "+field+"==1") {
				t.Run(o.name, func(t *testing.T) {
					stage := countSpecRepresented(t, o.root, source, outputs)
					if len(o.root.conditions) != 1 {
						t.Fatalf("wanted one root predicate: %+v", o.root.conditions)
					}
					c := o.root.conditions[0]
					if c.Field != field || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != stage.BindingIDs[i] || c.FieldBinding.BindingQueryPath != "" || c.FieldBinding.ScopeID != c.InputScopeID {
						t.Fatalf("derived count/group/axis falsely became row source or detached: %+v", c)
					}
				})
			}
		})
	}
}

func TestMakeSeriesCountLineageForeignAndJSON(t *testing.T) {
	for _, tc := range []struct {
		field   string
		ordinal int
	}{{"GroupAlias", 0}, {"Series", 1}, {"TS", 2}} {
		t.Run(tc.field, func(t *testing.T) {
			query := "let F=(X:(TS:datetime,G:string)){X | make-series Series=count() on TS step 1h by GroupAlias=G}; F(T) | where " + tc.field + "==1"
			for _, o := range countSpecPublicViews(t, query) {
				t.Run(o.name, func(t *testing.T) {
					if len(o.root.errors) != 0 || o.root.flow == nil || !o.root.flow.Complete || len(o.root.aggregations) != 0 || len(o.root.conditions) != 1 || o.body == nil {
						t.Fatalf("invocation prerequisite failed: %+v", o)
					}
					stage := countSpecRepresented(t, *o.body, "make-series Series=count() on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}})
					if len(o.body.conditions) != 0 {
						t.Fatal("caller predicate leaked into body")
					}
					c := o.root.conditions[0]
					if c.Field != tc.field || !c.IsComputed || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "/binding_graph/invocations/0/body" || c.FieldBinding.BindingID != stage.BindingIDs[tc.ordinal] || c.InputScopeID == "" {
						t.Fatalf("foreign derived-output identity/source hint: %+v", c)
					}
				})
			}
		})
	}
}

func TestMakeSeriesCountLineageClosedOutputAndJSON(t *testing.T) {
	for _, o := range countSpecPublicViews(t, "T | make-series Series=count() on TS step 1h by GroupAlias=G | where Extra==1") {
		t.Run(o.name, func(t *testing.T) {
			v := o.root
			if len(v.errors) != 0 || v.flow == nil || v.flow.Complete || len(v.conditions) != 1 {
				t.Fatalf("closed output prerequisite: %+v", v)
			}
			stage, scope := countSpecStageScope(t, v.flow)
			if stage.Source != "make-series Series=count() on TS step 1h by GroupAlias=G" || len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID == "" || len(stage.BindingIDs) != 3 || len(scope.BindingIDs) != 3 || scope.Pipeline != stage.Pipeline || scope.ParentID != stage.Inputs[0].ScopeID || len(v.aggregations) != 0 {
				t.Fatalf("closed count output inventory: %+v %+v", stage, scope)
			}
			for i, want := range []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}} {
				found := false
				for _, b := range v.flow.Bindings {
					if b.ID == stage.BindingIDs[i] {
						found = true
						if b.Field != want.field || b.Expression != want.expression || b.Kind != "assignment" || b.Ordinal != i || b.InputScopeID != stage.Inputs[0].ScopeID || scope.BindingIDs[i] != b.ID {
							t.Fatalf("closed output %d: %+v", i, b)
						}
					}
				}
				if !found {
					t.Fatalf("closed output %d missing", i)
				}
			}
			c := v.conditions[0]
			if stage.Effect != "project" || scope.Mode != "closed" || c.Field != "Extra" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" || c.SourceField != "" {
				t.Fatalf("extra input leaked through output closure: %+v %+v", stage, c)
			}
			found := false
			for _, d := range v.flow.Diagnostics {
				if d.StageID == c.StageID && d.Code == "field_not_in_scope" {
					found = true
				}
			}
			if !found {
				t.Fatalf("absent field lacks downstream diagnostic: %+v", v.flow.Diagnostics)
			}
		})
	}
}

func TestMakeSeriesCountLineageOpaqueBoundariesAndJSON(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"argument", "T | make-series Series=count(V) on TS step 1h by GroupAlias=G"},
		{"star_argument", "T | make-series Series=count(*) on TS step 1h by GroupAlias=G"},
		{"countif", "T | make-series Series=countif(true) on TS step 1h by GroupAlias=G"},
		{"unaliased", "T | make-series count() on TS step 1h by GroupAlias=G"},
		{"different_case", "T | make-series Series=COUNT() on TS step 1h by GroupAlias=G"},
		{"quoted_callee", "T | make-series Series=['count']() on TS step 1h by GroupAlias=G"},
		{"two_metrics", "T | make-series Series=count(), Other=sum(V) on TS step 1h by GroupAlias=G"},
		{"complex_axis", "T | make-series Series=count() on TS+1h step 1h by GroupAlias=G"},
		{"complex_group", "T | make-series Series=count() on TS step 1h by GroupAlias=G+1"},
		{"unaliased_group", "T | make-series Series=count() on TS step 1h by G"},
		{"two_groups", "T | make-series Series=count() on TS step 1h by GroupAlias=G, Other=H"},
		{"collision_group", "T | make-series Series=count() on TS step 1h by Series=G"},
		{"collision_axis", "T | make-series TS=count() on TS step 1h by GroupAlias=G"},
		{"zero", "T | make-series Series=count() on TS step 0h by GroupAlias=G"},
		{"null", "T | make-series Series=count() on TS step timespan(null) by GroupAlias=G"},
		{"month", "T | make-series Series=count() on TS step 1M by GroupAlias=G"},
		{"year", "T | make-series Series=count() on TS step 1y by GroupAlias=G"},
		{"step_expression", "T | make-series Series=count() on TS step 1h+1h by GroupAlias=G"},
		{"step_parentheses", "T | make-series Series=count() on TS step (1h) by GroupAlias=G"},
		{"negative_step", "T | make-series Series=count() on TS step -1h by GroupAlias=G"},
		{"missing_step", "T | make-series Series=count() on TS by GroupAlias=G"},
		{"alternate", "T | make-series Series=count() on TS in range(0,10,1) by GroupAlias=G"},
		{"kind", "T | make-series kind=nonempty Series=count() on TS step 1h by GroupAlias=G"},
		{"default", "T | make-series Series=count() default=0 on TS step 1h by GroupAlias=G"},
		{"from", "T | make-series Series=count() on TS from datetime(2026-01-01) step 1h by GroupAlias=G"},
		{"to", "T | make-series Series=count() on TS to datetime(2026-01-02) step 1h by GroupAlias=G"},
		{"scalar_axis", "let TS=datetime(2026-01-01); T | make-series Series=count() on TS step 1h by GroupAlias=G"},
		{"scalar_group", "let G=1; T | make-series Series=count() on TS step 1h by GroupAlias=G"},
		{"scalar_step", "let stride=1h; T | make-series Series=count() on TS step stride by GroupAlias=G"},
		{"shadowed_count", "let ['count']=(){1}; T | make-series Series=count() on TS step 1h by GroupAlias=G"},
		{"quoted_empty_argument", "T | make-series Series=count(['']) on TS step 1h by GroupAlias=G"},
		{"native_count_metric_name", "T | make-series count=count() on TS step 1h by GroupAlias=G"},
		{"native_count_axis_name", "T | make-series Series=count() on count step 1h by GroupAlias=G"},
		{"native_count_group_alias", "T | make-series Series=count() on TS step 1h by count=G"},
		{"native_count_group_leaf", "T | make-series Series=count() on TS step 1h by GroupAlias=count"},
		{"sum_empty_column", "T | make-series Series=sum(['']) on TS step 1h by GroupAlias=G"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if arithmeticGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if multipleGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if identifierStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if mainBoundsSeriesCheckPromotion(t, tc.query) || rangeSeriesCheckPromotion(t, tc.query) {
				return
			}
			for _, o := range countSpecPublicViews(t, tc.query) {
				t.Run(o.name, func(t *testing.T) { countSpecOpaque(t, o.root) })
			}
		})
	}
}

// Public Validate accepts source text, not reconstructed results. These eleven
// separately frozen corruption variants follow the existing private-finalizer
// spec pattern and require an unmodified real public-parser fixture first.
func TestMakeSeriesCountLineageValidatorCorruptions(t *testing.T) {
	for _, tc := range []struct{ name, fixture string }{
		{"opaque_downgrade", "main_downstream"},
		{"pipeline_mismatch", "main"},
		{"competing_owner", "main"},
		{"missing_axis", "main"},
		{"metric_argument_forgery", "main"},
		{"metric_passthrough", "main"},
		{"metric_generated", "main"},
		{"metric_output_read", "main"},
		{"local_physical_hint", "main_downstream"},
		{"foreign_physical_hint", "foreign"},
		{"opaque_missing_diagnostic", "known_opaque"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "T | make-series Series=count() on TS step 1h by GroupAlias=G"
			switch tc.fixture {
			case "main_downstream":
				query += " | where Series==1"
			case "foreign":
				query = "let F=(X:(TS:datetime,G:string)){X | make-series Series=count() on TS step 1h by GroupAlias=G}; F(T) | where Series==1"
			case "known_opaque":
				query = "T | make-series Series=count(V) on TS step 1h by GroupAlias=G"
			}
			r := ExtractConditions(query)
			owner := r
			if tc.fixture == "foreign" {
				if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
					t.Fatalf("foreign fixture prerequisite: %+v", r)
				}
				owner = r.BindingGraph.Invocations[0].Body
			}
			v := makeSeriesPublicView{owner.Errors, owner.Dataflow, owner.Conditions, owner.Aggregations}
			if tc.fixture == "known_opaque" {
				countSpecOpaque(t, v)
			} else {
				countSpecRepresented(t, v, "make-series Series=count() on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "count()"}, {"TS", "TS"}})
			}
			if tc.fixture == "main_downstream" || tc.fixture == "foreign" {
				if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || !r.Conditions[0].IsComputed || r.Conditions[0].Field != "Series" || r.Conditions[0].SourceField != "" || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" {
					t.Fatalf("unmodified hint fixture prerequisite: %+v", r)
				}
			}
			stage, scope := countSpecStageScope(t, owner.Dataflow)
			var metric *FieldBinding
			for i := range owner.Dataflow.Bindings {
				if owner.Dataflow.Bindings[i].StageID == stage.ID && owner.Dataflow.Bindings[i].Field == "Series" {
					metric = &owner.Dataflow.Bindings[i]
					break
				}
			}
			if tc.fixture != "known_opaque" && metric == nil {
				t.Fatal("count metric fixture prerequisite missing")
			}
			if tc.fixture == "main_downstream" || tc.fixture == "foreign" {
				if r.Conditions[0].FieldBinding.BindingID != metric.ID {
					t.Fatal("hint fixture reads wrong metric binding")
				}
				wantPath := ""
				if tc.fixture == "foreign" {
					wantPath = "/binding_graph/invocations/0/body"
				}
				if r.Conditions[0].FieldBinding.BindingQueryPath != wantPath {
					t.Fatal("hint fixture binding owner path prerequisite failed")
				}
			}
			switch tc.name {
			case "opaque_downgrade":
				stage.Effect = "opaque"
			case "pipeline_mismatch":
				scope.Pipeline++
			case "competing_owner":
				owner.Dataflow.Stages = append(owner.Dataflow.Stages, DataflowStage{ID: "competing-count-owner", Pipeline: stage.Pipeline, PipeStage: stage.PipeStage + 1, Command: "take", Source: "take 1", Effect: "retain", Inputs: append([]ScopeReference(nil), stage.Inputs...), OutputScopeID: stage.OutputScopeID})
			case "missing_axis":
				axis := stage.BindingIDs[2]
				stage.BindingIDs = stage.BindingIDs[:2]
				scope.BindingIDs = scope.BindingIDs[:2]
				kept := owner.Dataflow.Bindings[:0]
				for _, b := range owner.Dataflow.Bindings {
					if b.ID != axis {
						kept = append(kept, b)
					}
				}
				owner.Dataflow.Bindings = kept
			case "metric_argument_forgery":
				metric.Expression = "count(V)"
			case "metric_passthrough":
				metric.Kind = "passthrough"
			case "metric_generated":
				metric.Kind = "generated"
			case "metric_output_read":
				metric.InputScopeID = stage.OutputScopeID
			case "local_physical_hint", "foreign_physical_hint":
				r.Conditions[0].SourceField = "count"
			case "opaque_missing_diagnostic":
				kept := owner.Dataflow.Diagnostics[:0]
				for _, d := range owner.Dataflow.Diagnostics {
					if d.StageID != stage.ID || d.Code != "unsupported_stage_dataflow" {
						kept = append(kept, d)
					}
				}
				owner.Dataflow.Diagnostics = kept
			}
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				v := recover()
				failure, ok := v.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("expected controlled rejection of independent count corruption, got %T %v", v, v)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
