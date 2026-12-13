package kql

import "testing"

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
