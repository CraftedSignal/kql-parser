package kql

import (
	"encoding/json"
	"testing"
)

func TestClosedProjectionWildcardPublic(t *testing.T) {
	for _, selector := range []string{"project-away App*", "project-keep Keep*", "project-away Apple"} {
		t.Run(selector, func(t *testing.T) {
			q := "T | project Apple=src, Keep=other | " + selector + " | where Keep==1"
			p, s := ExtractConditions(q), AnalyzeQuery(q)
			for name, result := range map[string]struct {
				errors     []string
				flow       *QueryDataflow
				conditions []Condition
			}{
				"extract": {p.Errors, p.Dataflow, p.Conditions}, "semantic": {s.Errors, s.Dataflow, s.Conditions},
			} {
				if len(result.errors) != 0 || result.flow == nil || !result.flow.Complete {
					t.Fatalf("%s: errors=%v flow=%+v", name, result.errors, result.flow)
				}
				stage := result.flow.Stages[1]
				if stage.Effect != "project" || len(stage.BindingIDs) != 0 {
					t.Fatalf("%s stage=%+v", name, stage)
				}
				scope := result.flow.Scopes[2]
				if len(scope.RemovedFields) != 1 || scope.RemovedFields[0] != "Apple" {
					t.Fatalf("%s scope=%+v", name, scope)
				}
				if len(result.conditions) != 1 || result.conditions[0].FieldBinding == nil || result.conditions[0].FieldBinding.Kind != "binding" || result.conditions[0].FieldBinding.BindingID != result.flow.Bindings[1].ID {
					t.Fatalf("%s conditions=%+v", name, result.conditions)
				}
			}
		})
	}
}

func TestProjectionSelectorForeignBindingOwners(t *testing.T) {
	for _, tc := range []struct {
		op    string
		kinds []string
	}{
		{"project-away App*", []string{"absent", "absent", "binding"}},
		{"project-keep App*", []string{"binding", "binding", "absent"}},
	} {
		q := "let F=(T:(Apple:long)){T | " + tc.op + "}; F(datatable(Apple:long, AppExtra:long, Keep:long)[1,2,3]) | where Apple==1 and AppExtra==2 and Keep==3"
		for _, value := range allQueryAPIs(q) {
			assert := func(value any) {
				r := legacyParseResult(t, value)
				if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || len(r.Conditions) != 3 {
					t.Fatalf("%s: %+v", q, r)
				}
				inv := r.BindingGraph.Invocations[0]
				actual := inv.Arguments[0].Query
				if actual == nil || actual.Dataflow == nil || len(actual.Dataflow.Bindings) != 3 || inv.Body == nil || inv.Body.Dataflow == nil {
					t.Fatalf("missing owners: %+v", inv)
				}
				stage := inv.Body.Dataflow.Stages[0]
				if stage.Effect != "project" || len(stage.BindingIDs) != 0 {
					t.Fatalf("selector stage: %+v", stage)
				}
				for i, c := range r.Conditions {
					ref := c.FieldBinding
					if ref == nil || ref.Kind != tc.kinds[i] {
						t.Fatalf("%s: %+v", q, c)
					}
					if ref.Kind == "binding" && (ref.BindingID != actual.Dataflow.Bindings[i].ID || ref.BindingQueryPath != invocationActualPath) {
						t.Fatalf("actual binding owner: %+v", ref)
					}
					if ref.Kind == "absent" && (ref.BindingID != "" || ref.BindingQueryPath != "") {
						t.Fatalf("absent binding owner: %+v", ref)
					}
				}
			}
			assert(value)
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			switch value.(type) {
			case *ParseResult:
				var decoded ParseResult
				if err = json.Unmarshal(raw, &decoded); err != nil {
					t.Fatal(err)
				}
				assert(&decoded)
			case *SemanticQuery:
				var decoded SemanticQuery
				if err = json.Unmarshal(raw, &decoded); err != nil {
					t.Fatal(err)
				}
				assert(&decoded)
			}
		}
	}
}

func TestProjectionSelectorAliasBindingOwner(t *testing.T) {
	q := "let Rows=datatable(Apple:long, Keep:long)[1,2]; Rows | project-keep Keep* | where Keep==1"
	for _, value := range allQueryAPIs(q) {
		r := legacyParseResult(t, value)
		if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || len(r.Conditions) != 1 {
			t.Fatalf("%+v", r)
		}
		body := r.BindingGraph.Invocations[0].Body
		if body == nil || body.Dataflow == nil || len(body.Dataflow.Bindings) != 2 {
			t.Fatalf("%+v", body)
		}
		ref := r.Conditions[0].FieldBinding
		if ref == nil || ref.Kind != "binding" || ref.BindingID != body.Dataflow.Bindings[1].ID || ref.BindingQueryPath != "/binding_graph/invocations/0/body" {
			t.Fatalf("alias binding: %+v", ref)
		}
	}
}
