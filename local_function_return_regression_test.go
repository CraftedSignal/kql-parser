package kql

import (
	"strings"
	"testing"
)

func TestLocalFunctionReturnShapeAffectsOuterFunction(t *testing.T) {
	cases := []struct {
		name           string
		query          string
		wantComplete   bool
		wantDiagnostic bool
	}{
		{
			name:           "nested tabular function result",
			query:          `let F=(){let G=(){datatable(v:long)[1]}; G()}; F()`,
			wantComplete:   false,
			wantDiagnostic: true,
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
			name:           "tabular function after declaration",
			query:          `declare query_parameters(p:long); let F=(){Hidden | where X==1}; F()`,
			wantDiagnostic: true,
		},
		{
			name:           "tabular function after set",
			query:          `set query_take_max_records=10; let F=(){T | where a==1}; F()`,
			wantDiagnostic: true,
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
				if tc.wantDiagnostic && (len(result.errors) == 0 || !strings.Contains(strings.Join(result.errors, " "), "tabular user-defined function")) {
					t.Errorf("%s errors = %q, want tabular UDF diagnostic", api, result.errors)
				}
				if tc.wantDiagnostic {
					if result.flow != nil {
						t.Errorf("%s returned dataflow for unsupported nested tabular function: %+v", api, result.flow)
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
