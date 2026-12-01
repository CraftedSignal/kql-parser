package kql

import "testing"

func TestOpaqueStageDoesNotCommitPartialRemovals(t *testing.T) {
	for _, query := range []string{
		`T | project x=source | project-rename y=x, z=missing | where x==1`,
		`T | project x=source | project-rename y=x, y=missing | where x==1`,
		`T | project x=source | project-away x, f* | where x==1`,
	} {
		t.Run(query, func(t *testing.T) {
			p, s := ExtractConditions(query), AnalyzeQuery(query)
			for name, r := range map[string]struct {
				errors     []string
				flow       *QueryDataflow
				conditions []Condition
			}{"extract": {p.Errors, p.Dataflow, p.Conditions}, "analyze": {s.Errors, s.Dataflow, s.Conditions}} {
				if len(r.errors) > 0 || r.flow == nil || r.flow.Complete || len(r.conditions) != 1 || r.conditions[0].FieldBinding == nil || r.conditions[0].FieldBinding.Kind != "unknown" {
					t.Fatalf("%s errors=%v flow=%+v conditions=%+v", name, r.errors, r.flow, r.conditions)
				}
				if len(r.flow.Stages) < 2 || r.flow.Stages[1].Effect != "opaque" || len(r.flow.Stages[1].BindingIDs) != 0 {
					t.Fatalf("%s stages=%+v", name, r.flow.Stages)
				}
				for _, scope := range r.flow.Scopes {
					if scope.ID == r.flow.Stages[1].OutputScopeID && len(scope.RemovedFields) != 0 {
						t.Fatalf("%s opaque scope retained removals: %+v", name, scope)
					}
				}
			}
		})
	}
}
