package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestProjectionSelectorFiniteClosed(t *testing.T) {
	for _, tc := range []struct {
		selector string
		removed  []string
		complete bool
	}{
		{"project-away App*", []string{"Apple", "App"}, true},
		{"project-keep App*", []string{"apple", "Keep", "Deep"}, true},
		{"project-keep *eep", []string{"Apple", "App", "apple"}, true},
		{"project-away A*e", []string{"Apple"}, true},
		{"project-keep *", nil, true},
		{"project-away *", []string{"Apple", "App", "apple", "Keep", "Deep"}, true},
		{"project-away App*,*eep", []string{"Apple", "App", "Keep", "Deep"}, true},
		{"project-away App*,A*e", []string{"Apple", "App"}, true},
		{"project-away Apple,*eep", []string{"Apple", "Keep", "Deep"}, true},
		{"project-away *eep,Apple", []string{"Apple", "Keep", "Deep"}, true},
		{"project-away App*,NoMatch*", nil, false},
		{"project-keep App*,NoMatch*", nil, false},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			q := "T | project Apple=a, App=b, apple=c, Keep=d, Deep=e | " + tc.selector
			for _, api := range allQueryAPIs(q) {
				r := legacyParseResult(t, api)
				if len(r.Errors) != 0 || r.Dataflow == nil || r.Dataflow.Complete != tc.complete {
					t.Fatalf("%s: %+v", q, r)
				}
				stage := r.Dataflow.Stages[1]
				scope := r.Dataflow.Scopes[2]
				if scope.Mode == "opaque" && tc.complete || scope.Mode != "opaque" && !tc.complete || stage.Source != tc.selector || len(stage.BindingIDs) != 0 || !reflect.DeepEqual(scope.RemovedFields, tc.removed) {
					t.Fatalf("%s: stage=%+v scope=%+v", q, stage, scope)
				}
				raw, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var round ParseResult
				if err = json.Unmarshal(raw, &round); err != nil || !reflect.DeepEqual(round.Dataflow, r.Dataflow) {
					t.Fatalf("roundtrip %v", err)
				}
			}
		})
	}
}

func TestProjectionSelectorOpaqueBoundaries(t *testing.T) {
	for _, q := range []string{"T | project-away App*", "T | project-keep *", "T | project Apple=a, Keep=b | project-away Apple,NoMatch*", "T | project Apple=a | project-keep Missing"} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 || r.Dataflow == nil || r.Dataflow.Complete {
			t.Fatalf("%s: %+v", q, r)
		}
		stage := r.Dataflow.Stages[len(r.Dataflow.Stages)-1]
		scope := r.Dataflow.Scopes[len(r.Dataflow.Scopes)-1]
		if stage.Effect != "opaque" || len(scope.RemovedFields) != 0 {
			t.Fatalf("%s: %+v %+v", q, stage, scope)
		}
	}
}

func TestProjectionSelectorFormalVisibilityAndCarriedColumns(t *testing.T) {
	for _, tc := range []struct {
		selector string
		removed  []string
		complete bool
	}{
		{"project-away App*", []string{"Apple", "AppExtra"}, true},
		{"project-keep App*", []string{"Keep"}, true},
		{"project-away *", []string{"Apple", "AppExtra", "Keep"}, true},
		{"project-keep *", nil, true},
		{"project-away Keep*", nil, false},
		{"project-keep Keep*", nil, false},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			q := "let f=(T:(Apple:long)){T | " + tc.selector + "}; datatable(Apple:long, AppExtra:long, Keep:long)[1,2,3] | invoke f()"
			for _, api := range allQueryAPIs(q) {
				root := legacyParseResult(t, api)
				body := legacyOwnedBody(t, api, "f")
				if len(root.Errors) != 0 || body.Dataflow == nil || body.Dataflow.Complete != tc.complete {
					t.Fatalf("root=%+v body=%+v", root, body)
				}
				scope := body.Dataflow.Scopes[len(body.Dataflow.Scopes)-1]
				if !reflect.DeepEqual(scope.RemovedFields, tc.removed) || (scope.Mode == "opaque") == tc.complete {
					t.Fatalf("%s scope=%+v", q, scope)
				}
			}
		})
	}
}

func TestProjectionSelectorScopeBoundaries(t *testing.T) {
	for _, q := range []string{
		"datatable(Apple:long, Keep:long)[1,2] | project-away App* | where Keep==1",
		"let Rows=datatable(Apple:long, Keep:long)[1,2]; Rows | project-keep Keep* | where Keep==1",
		"T | project Apple=a, Keep=b | extend AppExtra=c | project-away App* | where Keep==1",
		"T | project Apple=a, Keep=b | project-rename AppNew=Apple | project-away App* | where Keep==1",
		"T | summarize Apple=count(), Keep=count() | project-keep Keep* | where Keep==1",
	} {
		for _, api := range allQueryAPIs(q) {
			r := legacyParseResult(t, api)
			if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 || r.Conditions[0].FieldBinding == nil || r.Conditions[0].FieldBinding.Kind != "binding" {
				t.Fatalf("%s: %+v", q, r)
			}
		}
	}
}

func TestProjectionSelectorTraversalCyclesAndBudgets(t *testing.T) {
	limits := defaultParseLimits()
	budget := &parseBudget{ctx: context.Background(), limits: limits}
	flow := &QueryDataflow{Scopes: []FieldScope{{ID: "s0", Mode: "inherit", ParentID: "s0"}}}
	b := &kqlDataflowBuilder{flow: flow, budget: budget, extractor: &conditionExtractor{}}
	if _, ok := b.projectionNames("s0", false); ok {
		t.Fatal("cycle certified")
	}
	limits.maxWork = 1
	b.budget = &parseBudget{ctx: context.Background(), limits: limits}
	defer func() {
		if _, ok := recover().(budgetAbort); !ok {
			t.Fatal("expected work limit")
		}
	}()
	b.projectionNames("s0", false)
}

func TestProjectionSelectorNormalizationOwnership(t *testing.T) {
	for _, q := range []string{
		"union Device*, *_CL, * | project Apple=a, Keep=b | project-away App* | where Keep==1",
		"union withsource=Origin (Device*) | project Apple=a, Keep=b | project-keep *eep | where Keep==1",
		"T | join (U | project Apple=a, Keep=b | project-away App*) on Keep",
	} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 || r.Dataflow == nil {
			t.Fatalf("%s: %+v", q, r)
		}
		if len(r.Joins) > 0 {
			if !reflect.DeepEqual(r.Joins[0].ExposedFields, []string{"Keep"}) {
				t.Fatalf("nested %s: %+v", q, r.Joins[0])
			}
			continue
		}
		var stage *DataflowStage
		for i := range r.Dataflow.Stages {
			if r.Dataflow.Stages[i].Command == "project-away" || r.Dataflow.Stages[i].Command == "project-keep" {
				stage = &r.Dataflow.Stages[i]
			}
		}
		if stage == nil || stage.Effect != "project" || !strings.Contains(stage.Source, "*") {
			t.Fatalf("%s: %+v", q, stage)
		}
	}
	for _, q := range []string{"union Device*, *_CL, * | where Text=='project-away App*'", "union Device*, *_CL, * // project-keep X*\n | where X==1"} {
		r := ExtractConditions(q)
		if len(r.Errors) != 0 || !reflect.DeepEqual(r.DataSourcePatterns, []string{"Device*", "*_CL", "*"}) {
			t.Fatalf("%s: errors=%v patterns=%v", q, r.Errors, r.DataSourcePatterns)
		}
	}
}

func TestProjectionSelectorBindingOwnership(t *testing.T) {
	for _, q := range []string{
		"T | project Apple=a, Keep=b | project-away App* | where Apple==1 and Keep==2",
		"T | project Apple=a, Keep=b | project-keep Keep* | where Apple==1 and Keep==2",
		"T | project Apple=a, Keep=b | project-away Apple | extend Apple=c | project-keep App* | where Apple==1 and Keep==2",
	} {
		for _, api := range allQueryAPIs(q) {
			r := legacyParseResult(t, api)
			if len(r.Errors) != 0 || r.Dataflow == nil || len(r.Conditions) != 2 {
				t.Fatalf("%s: %+v", q, r)
			}
			first, second := r.Conditions[0].FieldBinding, r.Conditions[1].FieldBinding
			if strings.Contains(q, "extend") {
				if first == nil || first.Kind != "binding" || second == nil || second.Kind != "absent" {
					t.Fatalf("%s: %+v", q, r.Conditions)
				}
			} else if first == nil || first.Kind != "absent" || second == nil || second.Kind != "binding" || second.BindingID != r.Dataflow.Bindings[1].ID {
				t.Fatalf("%s: %+v", q, r.Conditions)
			}
		}
	}
}

func TestProjectionSelectorCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	q := "T | project Apple=a,Keep=b | project-away App*"
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), func() *ParseResult {
		s := AnalyzeQueryContext(ctx, q)
		return &ParseResult{Errors: s.Errors, Dataflow: s.Dataflow}
	}()} {
		if len(r.Errors) == 0 || r.Dataflow != nil {
			t.Fatalf("canceled result: %+v", r)
		}
	}
}

func TestProjectionSelectorLiteralStarAndEmptySchema(t *testing.T) {
	for _, tc := range []struct {
		op      string
		removed []string
	}{
		{"project-keep ['App*']", []string{"Apple"}}, {"project-away ['App*']", []string{"App*"}},
	} {
		q := "T | project Apple=a, ['App*']=b | " + tc.op
		for _, value := range allQueryAPIs(q) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete {
				t.Fatalf("%s: %+v", q, r)
			}
			scope := r.Dataflow.Scopes[len(r.Dataflow.Scopes)-1]
			if !reflect.DeepEqual(scope.RemovedFields, tc.removed) {
				t.Fatalf("%s: %+v", q, scope)
			}
		}
	}
	for _, op := range []string{"project-away *", "project-keep *"} {
		q := "datatable(A:long)[1] | project-away * | " + op
		for _, value := range allQueryAPIs(q) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.Dataflow == nil || r.Dataflow.Complete {
				t.Fatalf("%s: %+v", q, r)
			}
			stage := r.Dataflow.Stages[len(r.Dataflow.Stages)-1]
			scope := r.Dataflow.Scopes[len(r.Dataflow.Scopes)-1]
			if stage.Effect != "opaque" || len(scope.RemovedFields) != 0 {
				t.Fatalf("%s: %+v %+v", q, stage, scope)
			}
		}
	}
}
