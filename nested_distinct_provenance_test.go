package kql

import (
	"strings"
	"testing"
)

func TestNestedDistinctNormalizationRetainsScalarSourceOwnership(t *testing.T) {
	cases := []struct {
		name  string
		query string
		stage string
	}{
		{
			name:  "trailing spaces before pipe",
			query: `T | sample-distinct toscalar(U | where Flag==true | distinct tostring(F)   | count) of Name | where A==1`,
			stage: `distinct tostring(F)`,
		},
		{
			name:  "trailing tab before pipe",
			query: "T | sample-distinct toscalar(U | where Flag==true | distinct tostring(F)\t| count) of Name | where A==1",
			stage: `distinct tostring(F)`,
		},
		{
			name:  "inline block comment before pipe",
			query: `T | sample-distinct toscalar(U | where Flag==true | distinct tostring(F) /* note */ | count) of Name | where A==1`,
			stage: `distinct tostring(F) /* note */`,
		},
		{
			name:  "line comment before pipe",
			query: "T | sample-distinct toscalar(U | where Flag==true | distinct tostring(F) // note\n | count) of Name | where A==1",
			stage: "distinct tostring(F) // note",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := ExtractConditions(tc.query)
			b := AnalyzeQuery(tc.query)
			if len(a.Errors) != 0 || len(b.Errors) != 0 {
				t.Fatalf("valid nested distinct failed: extract=%v analyze=%v", a.Errors, b.Errors)
			}
			if len(a.Conditions) != 2 || len(b.Conditions) != 2 || !a.ExpressionIncomplete || !b.ExpressionIncomplete || a.Expression != nil || b.Expression != nil {
				t.Fatalf("scalar/outer filters lost or falsely completed: extract=%+v analyze=%+v", a, b)
			}
			for name, conditions := range map[string][]Condition{"extract": a.Conditions, "analyze": b.Conditions} {
				inner, outer := false, false
				for _, c := range conditions {
					inner = inner || (c.Field == "Flag" && c.Pipeline != 0)
					outer = outer || (c.Field == "A" && c.Pipeline == 0)
				}
				if !inner || !outer {
					t.Errorf("%s lost source ownership: %+v", name, conditions)
				}
			}
			for name, dataflow := range map[string]*QueryDataflow{"extract": a.Dataflow, "analyze": b.Dataflow} {
				var found bool
				for _, stage := range dataflow.Stages {
					if stage.Command == "distinct" && strings.HasPrefix(stage.Source, tc.stage) {
						found = true
					}
				}
				if !found {
					t.Errorf("%s authored distinct source not preserved: %+v", name, dataflow)
				}
			}
		})
	}
}
