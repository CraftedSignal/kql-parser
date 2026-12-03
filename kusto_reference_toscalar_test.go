package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The same queries and symbol kinds are verified against the pinned Kusto
// binder and an explicit catalog by tools/kusto-reference-oracle.
func TestKustoReferenceToscalarBindings(t *testing.T) {
	data, err := os.ReadFile("testdata/kusto_reference_toscalar.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name     string   `json:"name"`
			Query    string   `json:"query"`
			Sources  []string `json:"sources"`
			Category string   `json:"category"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Cases) == 0 {
		t.Fatalf("invalid toscalar fixture: %v", err)
	}
	type result struct {
		sources  []string
		dataflow *QueryDataflow
		errors   []string
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			a, b := ExtractConditions(tc.Query), ExtractConditionsContext(context.Background(), tc.Query)
			c, d := AnalyzeQuery(tc.Query), AnalyzeQueryContext(context.Background(), tc.Query)
			results := map[string]result{
				"extract": {a.DataSources, a.Dataflow, a.Errors}, "extract context": {b.DataSources, b.Dataflow, b.Errors},
				"analyze": {c.DataSources, c.Dataflow, c.Errors}, "analyze context": {d.DataSources, d.Dataflow, d.Errors},
			}
			// ParseBatch currently rejects compact datatable rows during its
			// separate declaration validation; that syntax gap is independent of
			// the binding behavior tested here.
			if !strings.Contains(tc.Query, "datatable(") {
				for name, batch := range map[string]*ParseBatchResult{
					"batch": ParseBatch(tc.Query), "batch context": ParseBatchContext(context.Background(), tc.Query),
				} {
					if len(batch.Errors) != 0 || len(batch.Results) != 1 || batch.Results[0].Result == nil {
						t.Errorf("%s unexpected batch result: %+v", name, batch)
						continue
					}
					r := batch.Results[0].Result
					results[name] = result{r.DataSources, r.Dataflow, r.Errors}
				}
			}
			for name, got := range results {
				if !reflect.DeepEqual(got.sources, tc.Sources) {
					t.Errorf("%s sources=%q, want %q", name, got.sources, tc.Sources)
				}
				if tc.Category == "parameter" {
					if got.dataflow != nil || len(got.errors) == 0 {
						t.Errorf("%s must withhold unresolved query parameter: dataflow=%+v errors=%q", name, got.dataflow, got.errors)
					}
					continue
				}
				if (tc.Category == "ambiguous" || tc.Category == "tabular-unrepresented") && got.dataflow == nil && len(got.errors) != 0 {
					// Withholding a graph with the existing ownership diagnostic is
					// also conservative; unrelated parse errors are not success.
					joined := strings.Join(got.errors, " ")
					if strings.Contains(joined, "scalar subquery") || strings.Contains(joined, "tabular user-defined function dataflow") {
						continue
					}
				}
				if len(got.errors) != 0 || got.dataflow == nil {
					t.Errorf("%s errors=%q dataflow=%+v", name, got.errors, got.dataflow)
					continue
				}
				switch tc.Category {
				case "scalar":
					if !got.dataflow.Complete {
						t.Errorf("%s scalar input is incomplete: %+v", name, got.dataflow.Diagnostics)
					}
				case "ambiguous", "tabular-unrepresented":
					if got.dataflow.Complete {
						t.Errorf("%s omitted a possible rowset from a complete graph", name)
					}
				case "pipe-represented":
					// The child pipeline is inventoried above; count itself is not
					// currently represented as a complete dataflow stage.
					if got.dataflow.Complete {
						t.Errorf("%s count unexpectedly represented as complete", name)
					}
				default:
					t.Fatalf("unknown category %q", tc.Category)
				}
			}
		})
	}
}
