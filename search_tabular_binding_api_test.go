package kql

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// These source/owner expectations were frozen before implementation, independently
// of parser output. Removing search dependency linking must fail search-open.
func TestSearchTabularBindingContract(t *testing.T) {
	raw, err := os.ReadFile("testdata/search_tabular_binding_contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			ID       string         `json:"id"`
			Query    string         `json:"query"`
			Expected map[string]any `json:"expected"`
			Spans    []struct {
				Text  string `json:"authored_text"`
				Start int    `json:"start_byte"`
				End   int    `json:"end_byte"`
			} `json:"expected_operand_spans"`
			Sources []string `json:"expected_root_sources"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			q := tc.Query
			for _, api := range []struct {
				name  string
				value any
			}{
				{"extract", ExtractConditions(q)}, {"extract context", ExtractConditionsContext(context.Background(), q)},
				{"extract declarations", ExtractConditionsWithDeclarations(q)}, {"extract declarations context", ExtractConditionsWithDeclarationsContext(context.Background(), q)},
				{"semantic", AnalyzeQuery(q)}, {"semantic context", AnalyzeQueryContext(context.Background(), q)},
				{"semantic declarations", AnalyzeQueryWithDeclarations(q)}, {"semantic declarations context", AnalyzeQueryWithDeclarationsContext(context.Background(), q)},
			} {
				t.Run(api.name, func(t *testing.T) {
					b, e := json.Marshal(api.value)
					if e != nil {
						t.Fatal(e)
					}
					var r map[string]any
					if e = json.Unmarshal(b, &r); e != nil {
						t.Fatal(e)
					}
					var searches []map[string]any
					var visit func(any)
					visit = func(v any) {
						switch x := v.(type) {
						case map[string]any:
							if s, ok := x["search"].(map[string]any); ok {
								searches = append(searches, s)
							}
							for _, child := range x {
								visit(child)
							}
						case []any:
							for _, child := range x {
								visit(child)
							}
						}
					}
					visit(r)
					// Expression/fragments can project the same source leaf. Count each owned
					// occurrence only once, while retaining every distinct operand span.
					links := map[string]map[string]any{}
					var graph map[string]any
					graph, _ = r["binding_graph"].(map[string]any)
					invs := map[string]map[string]any{}
					if graph != nil {
						for _, v := range graph["invocations"].([]any) {
							inv := v.(map[string]any)
							invs[inv["id"].(string)] = inv
						}
					}
					for _, s := range searches {
						for _, v := range searchContractArray(s["tabular_inputs"]) {
							link := v.(map[string]any)
							id := link["invocation_id"].(string)
							links[id] = link
							inv := invs[id]
							if inv == nil {
								t.Fatalf("missing invocation %s", id)
							}
							span := inv["source_span"].(map[string]any)
							a, z := int(span["start_byte"].(float64)), int(span["end_byte"].(float64))
							if a < 0 || z > len(q) || a >= z {
								t.Fatalf("bad operand span %v", span)
							}
							matched := false
							for i, w := range tc.Spans {
								if tc.ID == "search-two-stages" && i > 0 {
									continue
								}
								if a == w.Start && z == w.End && q[a:z] == w.Text {
									matched = true
								}
							}
							if !matched {
								t.Fatalf("not an authored expected operand: %v", span)
							}
							owner, ok := s["source_span"].(map[string]any)
							if !ok {
								t.Fatal("missing containing search span")
							}
							lo, hi := int(owner["start_byte"].(float64)), int(owner["end_byte"].(float64))
							if lo > a || hi < z || lo < 0 || hi > len(q) || q[lo:hi] != s["text"] {
								t.Fatalf("search text/span mismatch %v", owner)
							}
							if s["environment_id"] == nil || s["stage_id"] == nil || s["input_scope_id"] == nil {
								t.Fatal("missing search owner")
							}
							if link["operand_ordinal"] != float64(0) || link["column_ordinal"] != float64(0) {
								t.Fatal("wrong bounded operand role")
							}
							if want, ok := tc.Expected["resolution"].(string); ok && link["resolution"] != want {
								t.Fatalf("resolution %v want %v", link, want)
							}
						}
					}
					if !strings.HasPrefix(tc.ID, "where-") {
						want := 0
						for _, k := range []string{"links", "search_links", "tabular_IDs_links"} {
							if n, ok := tc.Expected[k].(float64); ok {
								want = int(n)
							}
						}
						if len(links) != want {
							t.Fatalf("search links=%d want %d; %s", len(links), want, b)
						}
					}
					if want, ok := tc.Expected["root_expression_incomplete"].(bool); ok {
						got, _ := r["expression_incomplete"].(bool)
						if got != want {
							t.Fatalf("incomplete=%v want %v; %s", got, want, b)
						}
					}
					if want, ok := tc.Expected["binding_graph_complete"].(bool); ok {
						if graph == nil || graph["complete"] != want {
							t.Fatalf("binding graph complete want %v; %s", want, b)
						}
					}
					if want, ok := tc.Expected["root_dataflow_complete"].(bool); ok {
						flow, _ := r["dataflow"].(map[string]any)
						if flow == nil || flow["complete"] != want {
							t.Fatalf("dataflow complete want %v; %s", want, b)
						}
					}
					if tc.Sources != nil {
						var got []string
						for _, s := range searchContractArray(r["data_sources"]) {
							got = append(got, s.(string))
						}
						want := append([]string(nil), tc.Sources...)
						sort.Strings(got)
						sort.Strings(want)
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("sources=%v want %v", got, want)
						}
					}
					for _, v := range searchContractArray(r["conditions"]) {
						if v.(map[string]any)["field"] == "Flag" {
							t.Fatal("child Flag filter flattened")
						}
					}
					// Exercise the real typed JSON model independently of generic inspection.
					if strings.HasPrefix(api.name, "extract") {
						var typed ParseResult
						if e = json.Unmarshal(b, &typed); e != nil {
							t.Fatal(e)
						}
						back, _ := json.Marshal(typed)
						if string(back) != string(b) {
							t.Fatal("typed extraction JSON lost metadata")
						}
					} else {
						var typed SemanticQuery
						if e = json.Unmarshal(b, &typed); e != nil {
							t.Fatal(e)
						}
						back, _ := json.Marshal(typed)
						if string(back) != string(b) {
							t.Fatal("typed semantic JSON lost metadata")
						}
					}
				})
			}
		})
	}
}
func searchContractArray(v any) []any { a, _ := v.([]any); return a }
