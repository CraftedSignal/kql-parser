package kql

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The same fixtures are checked against the pinned Kusto semantic binder by
// tools/kusto-reference-oracle. These assertions compare our public inventories.
func TestKustoReferenceSourceBindings(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_bindings.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name        string     `json:"name"`
			BindingOnly bool       `json:"binding_only"`
			Probe       string     `json:"probe"`
			Alias       bool       `json:"alias"`
			Query       string     `json:"query"`
			Sources     []string   `json:"sources"`
			JoinSources [][]string `json:"join_sources"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no reference binding cases")
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.BindingOnly {
				// These official-valid fork/facet bodies still have independent
				// parser normalization limitations. Test the scope classifier
				// against the same oracle without claiming public syntax parity.
				at := strings.LastIndex(tc.Query, tc.Probe)
				if at < 0 {
					t.Fatal("missing scope probe")
				}
				scan := &sourcePatternScan{aliases: sourceAliasBindings(tc.Query, searchTokens(tc.Query, nil), nil)}
				_, alias := scan.aliasSelector(tc.Query[at:], at)
				if alias != tc.Alias {
					t.Fatalf("binding-only alias=%t want %t", alias, tc.Alias)
				}
				return
			}
			assertShortSourceAPIs(t, tc.Query, tc.Sources)
			if tc.JoinSources != nil {
				extracted, semantic := ExtractConditions(tc.Query), AnalyzeQuery(tc.Query)
				for i, want := range tc.JoinSources {
					for name, got := range map[string][]string{"extract": extracted.Joins[i].Subsearch.DataSources, "semantic": semantic.Joins[i].Subquery.DataSources} {
						if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
							t.Errorf("%s child%d=%v want %v", name, i, got, want)
						}
					}
				}
			}
		})
	}
}
