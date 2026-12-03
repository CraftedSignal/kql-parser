package kql

import (
	"strings"
	"testing"
)

// Kusto.Language 12.4.1 accepts each query with T in the catalog. Constructors
// and operators produce tables; the built-in expressions return scalars.
func TestToscalarInputShapeReference(t *testing.T) {
	cases := []struct {
		query   string
		tabular bool
	}{
		{`T | extend X=toscalar(range x from 1 to 3 step 1)`, true},
		{`let U=range x from 1 to 3 step 1; T | extend X=toscalar(U)`, true},
		{`T | extend X=toscalar(print x=1)`, true},
		{`let U=print x=1; T | extend X=toscalar(U)`, true},
		{`T | extend X=toscalar(search 'x')`, true},
		{`let U=search 'x'; T | extend X=toscalar(U)`, true},
		{`T | extend X=toscalar(find in (T) where a==1)`, true},
		{`let now=(){datatable(v:long)[1]}; T | extend X=toscalar(now())`, true},
		{`T | extend X=toscalar(now())`, false},
		{`T | extend X=toscalar(ago(1h))`, false},
		{`T | extend X=toscalar(array_length(dynamic([1])))`, false},
		{`T | extend X=toscalar(abs(-1))`, false},
		{`T | extend X=toscalar(round(1.2))`, false},
		{`T | extend X=toscalar(max_of(1,2))`, false},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			parsed, semantic := ExtractConditions(tc.query), AnalyzeQuery(tc.query)
			for api, result := range map[string]struct {
				flow   *QueryDataflow
				errors []string
			}{"extract": {parsed.Dataflow, parsed.Errors}, "analyze": {semantic.Dataflow, semantic.Errors}} {
				if tc.tabular {
					if result.flow != nil && result.flow.Complete {
						t.Errorf("%s omitted a tabular input from a complete graph", api)
					}
					joined := strings.Join(result.errors, " ")
					if result.flow == nil && !strings.Contains(joined, "scalar subquery") && !strings.Contains(joined, "malformed or unsupported search syntax") {
						t.Errorf("%s missing scalar subquery diagnostic: %q", api, result.errors)
					}
				} else if len(result.errors) != 0 || result.flow == nil || !result.flow.Complete {
					t.Errorf("%s scalar input misclassified: dataflow=%+v errors=%q", api, result.flow, result.errors)
				}
			}
		})
	}
}
