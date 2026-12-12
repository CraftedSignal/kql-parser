package kql

import "testing"

// Unknown physical names exercise authored-source inventory, not server catalog
// acceptance. Local lets precede the final return expression in these bodies.
func TestBindingSourceContract(t *testing.T) {
	cases := []struct {
		name    string
		prefix  string
		sources []string
		hidden  bool
	}{
		{"physical-compact", `let F=(){U}; let Outer=(){toscalar(F()|count)};`, []string{"U", "T"}, true},
		{"physical-spaced", `let F=(){ U }; let Outer=(){toscalar(F()|count)};`, []string{"U", "T"}, true},
		{"physical-quoted", `let F=(){['Ué']}; let Outer=(){toscalar(F()|count)};`, []string{"Ué", "T"}, true},
		{"local-let-physical", `let F=(){let Q=1; U}; let Outer=(){toscalar(F()|count)};`, []string{"U", "T"}, true},
		{"local-let-physical-quoted", `let F=(){let Q=1; ['Ué']}; let Outer=(){toscalar(F()|count)};`, []string{"Ué", "T"}, true},
		{"bound-local-scalar-wrapper", `let Outer=(){let Q=toscalar(U|count); Q};`, []string{"U", "T"}, true},
		{"bound-table-formal", `let F=(Tab:(v:long)){let Q=1; Tab}; let Outer=(){toscalar(F(U)|count)};`, []string{"T", "U"}, true},
		{"bound-scalar-formal", `let F=(Q:long){let Z=1; Q}; let Outer=(){F(1)};`, []string{"T"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkScalarScopeAPIs(t, scalarScopeCase{
				Name: tc.name, Query: tc.prefix + ` T|where a==Outer() | where ['méssage'] == 'café🧁scope'`,
				Sources: tc.sources, Hidden: tc.hidden, Field: "méssage", ScalarText: "a==Outer()",
				LiteralSource: `'café🧁scope'`, LiteralValue: "café🧁scope",
			})
		})
	}
}
