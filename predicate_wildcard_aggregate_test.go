package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestPredicateWildcardAggregateSymbolic(t *testing.T) {
	q := `Events | summarize arg_max(Time, *) by User | distinct User`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Aggregations) != 1 {
		t.Fatalf("result: %#v", r)
	}
	flow := r.Dataflow
	if len(flow.Stages) != 2 || len(flow.Scopes) != 3 || len(flow.Bindings) != 2 {
		t.Fatalf("flow shape: %+v", flow)
	}
	a, d := flow.Stages[0], flow.Stages[1]
	group, output := flow.Bindings[0], flow.Bindings[1]
	result := r.Aggregations[0].Result
	if a.Source != `summarize arg_max(Time, *) by User` || a.Effect != "aggregate" || d.Source != "distinct User" || d.Effect != "project" || d.Inputs[0].ScopeID != a.OutputScopeID || group.Expression != "User" || group.Field != "User" || group.Kind != "group" || group.StageID != a.ID || group.InputScopeID != a.Inputs[0].ScopeID || group.Ordinal != 0 || output.Field != "User" || output.Kind != "passthrough" || output.StageID != d.ID || output.InputScopeID != a.OutputScopeID || flow.Scopes[1].Mode != "opaque" || !flow.Scopes[1].SchemaUnknown || !reflect.DeepEqual(flow.Scopes[1].BindingIDs, []string{group.ID}) || flow.Scopes[2].Mode != "closed" || !reflect.DeepEqual(flow.Scopes[2].BindingIDs, []string{output.ID}) || output.Ordinal != 0 || result == nil || !result.Complete || !result.SchemaUnknown || result.WildcardInputScopeID != a.Inputs[0].ScopeID || result.Expression != `arg_max(Time, *)` || len(result.Outputs) != 0 || r.Aggregations[0].BindingID != "" {
		t.Fatalf("symbolic ownership: %#v", r)
	}
	b, _ := json.Marshal(r)
	var got struct {
		Dataflow struct {
			Scopes []struct {
				SchemaUnknown bool `json:"schema_unknown"`
			} `json:"scopes"`
		} `json:"dataflow"`
		Aggregations []struct {
			Result struct {
				Complete             bool   `json:"complete"`
				SchemaUnknown        bool   `json:"schema_unknown"`
				WildcardInputScopeID string `json:"wildcard_input_scope_id"`
			} `json:"result"`
		} `json:"aggregations"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Aggregations[0].Result.Complete || !got.Aggregations[0].Result.SchemaUnknown || got.Aggregations[0].Result.WildcardInputScopeID != a.Inputs[0].ScopeID || !got.Dataflow.Scopes[1].SchemaUnknown {
		t.Fatalf("symbolic wildcard missing: %s", b)
	}
}

func TestPredicateWildcardAggregateBoundaries(t *testing.T) {
	for _, q := range []string{`Events | summarize arg_min(Time, *) by User`, `Events | summarize arg_max(Time, *, Id) by User`, `Events | summarize A=arg_max(Time, *) by User`, `Events | summarize count(), arg_max(Time, *) by User`, `Events | summarize arg_max(Time+1, *) by User`, `Events | summarize arg_max(Time, *) by strcat(User,"x")`, `Events | project Other=1 | summarize arg_max(Time, *) by User`} {
		t.Run(q, func(t *testing.T) {
			r := ExtractConditions(q)
			if r.Dataflow == nil {
				return
			}
			for _, a := range r.Aggregations {
				if a.Result != nil && a.Result.SchemaUnknown {
					t.Fatalf("unsupported symbolic form: %#v", r)
				}
			}
		})
	}
	q := `Events | summarize arg_max(Time, *) by User | where Other==1`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "unknown" {
		t.Fatalf("unknown output field: %#v", r)
	}
}

func TestPredicateWildcardAggregateRejectsForgedMetadata(t *testing.T) {
	for name, mutate := range map[string]func(*ParseResult){"wrong input": func(r *ParseResult) { r.Aggregations[0].Result.WildcardInputScopeID = "missing" }, "missing schema": func(r *ParseResult) { r.Dataflow.Scopes[1].SchemaUnknown = false }, "closed wildcard": func(r *ParseResult) { r.Dataflow.Scopes[1].Mode = "closed" }, "foreign group": func(r *ParseResult) { r.Dataflow.Bindings[0].StageID = "missing" }, "incomplete owner": func(r *ParseResult) { r.Aggregations[0].Result.Complete = false }} {
		t.Run(name, func(t *testing.T) {
			r := ExtractConditions(`Events | summarize arg_max(Time, *) by User | distinct User`)
			mutate(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				if recover() == nil {
					t.Fatal("forged metadata accepted")
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}
