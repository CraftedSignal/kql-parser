package kql

import (
	"testing"
)

func TestLocalFunctionReturnShapeAffectsOuterFunction(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		wantComplete bool
		wantBinding  bool
	}{
		{
			name:         "nested tabular function result",
			query:        `let F=(){let G=(){datatable(v:long)[1]}; G()}; F()`,
			wantComplete: true,
			wantBinding:  true,
		},
		{
			name:         "nested scalar formal result",
			query:        `let F=(){let G=(q:long){q}; G(1)}; T | extend X=F()`,
			wantComplete: true,
		},
		{
			name:         "captured scalar function literal return",
			query:        `let G=(){1}; let F=(){G()}; T | extend X=toscalar(F())`,
			wantComplete: true,
		},
		{
			name:         "captured scalar formal return",
			query:        `let G=(q:long){q}; let F=(){G(1)}; T | extend X=toscalar(F())`,
			wantComplete: true,
		},
		{
			name:         "scalar let after declaration",
			query:        `declare query_parameters(p:long); let U=1; T | extend X=toscalar(U)`,
			wantComplete: true,
		},
		{
			name:         "scalar function alias after declaration",
			query:        `declare query_parameters(p:long); let G=(q:long){q}; let U=G(1); T | extend X=toscalar(U)`,
			wantComplete: true,
		},
		{
			name:         "tabular function after declaration",
			wantComplete: true,
			query:        `declare query_parameters(p:long); let F=(){Hidden | where X==1}; F()`,
			wantBinding:  true,
		},
		{
			name:         "tabular function after set",
			wantComplete: true,
			query:        `set query_take_max_records=10; let F=(){T | where a==1}; F()`,
			wantBinding:  true,
		},
		{
			name:         "scalar let before interleaved declaration",
			query:        `let U=1; declare query_parameters(p:long); T | extend X=toscalar(U)`,
			wantComplete: true,
		},
		{
			name:         "scalar let between declarations",
			query:        `declare query_parameters(p:long); let U=1; declare query_parameters(q:long); T | extend X=toscalar(U)`,
			wantComplete: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, semantic := ExtractConditions(tc.query), AnalyzeQuery(tc.query)
			for api, result := range map[string]struct {
				errors []string
				flow   *QueryDataflow
			}{
				"extract": {parsed.Errors, parsed.Dataflow},
				"analyze": {semantic.Errors, semantic.Dataflow},
			} {
				if tc.wantBinding {
					var value any = parsed
					if api == "analyze" {
						value = semantic
					}
					root := legacyParseResult(t, value)
					body := legacyOwnedBody(t, value, "F")
					if len(result.errors) != 0 || root.Dataflow == nil || root.Dataflow.Complete != tc.wantComplete || len(root.Dataflow.Scopes) != 1 || root.Dataflow.Scopes[0].Mode != "reference" || root.Dataflow.Scopes[0].Target == nil || root.Dataflow.Scopes[0].Target.QueryPath != "/binding_graph/invocations/0/body" || body.Dataflow == nil || root.Dataflow.Scopes[0].Target.ScopeID != body.Dataflow.OutputScopeID {
						t.Fatalf("%s function output ownership changed: %+v", api, root)
					}
					if tc.name == "nested tabular function result" {
						nested := legacyOwnedBody(t, value, "G")
						if body.Dataflow == nil || len(body.Dataflow.Scopes) != 1 || body.Dataflow.Scopes[0].Mode != "reference" || body.Dataflow.Scopes[0].Target == nil || body.Dataflow.Scopes[0].Target.QueryPath != "/binding_graph/invocations/1/body" || nested.Dataflow == nil || body.Dataflow.Scopes[0].Target.ScopeID != nested.Dataflow.OutputScopeID || len(nested.Pipelines) != 1 || nested.Pipelines[0].Source != "datatable(v:long)[1]" {
							t.Fatalf("nested authored return ownership lost: F=%+v G=%+v", body, nested)
						}
						if !root.BindingGraph.Complete || !nested.Dataflow.Complete || len(nested.Dataflow.Bindings) != 1 || nested.Dataflow.Bindings[0].Field != "v" || nested.Dataflow.Bindings[0].Kind != "generated" || nested.Dataflow.Bindings[0].DeclaredType != "long" {
							t.Fatalf("nested constructor owner lost: %+v", nested)
						}
					} else {
						field := "X"
						source := "Hidden"
						if tc.name == "tabular function after set" {
							field = "a"
							source = "T"
						}
						if len(body.Conditions) != 1 || body.Conditions[0].Field != field || body.Conditions[0].Operator != "==" || body.Conditions[0].Value != "1" || body.Expression == nil || len(body.DataSources) != 1 || body.DataSources[0] != source {
							t.Fatalf("authored function body changed: %+v", body)
						}
					}
					continue
				}
				if result.flow == nil {
					t.Errorf("%s returned nil dataflow; errors=%q", api, result.errors)
					continue
				}
				if len(result.errors) != 0 {
					t.Errorf("%s unexpected errors=%q", api, result.errors)
				}
				if result.flow.Complete != tc.wantComplete {
					t.Errorf("%s dataflow = %+v, want complete=%v; errors=%q", api, result.flow, tc.wantComplete, result.errors)
				}
			}
		})
	}
}
