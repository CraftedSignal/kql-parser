package kql

import "testing"

// Function identifiers are case-sensitive, including aggregate functions.
// https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestAggregateFunctionSymbolsPreserveCase(t *testing.T) {
	for _, function := range []string{"SUM", "Sum", "COUNT", "Count", "MAKE_BAG", "Make_Set", "ARG_MAX"} {
		for _, alias := range []string{"", "Metric = "} {
			query := `T | summarize ` + alias + function + `(Value) | where Marker == 1`
			p, s := ExtractConditions(query), AnalyzeQuery(query)
			for _, r := range []*ParseResult{p, {Aggregations: s.Aggregations, Dataflow: s.Dataflow, Conditions: s.Conditions, Errors: s.Errors}} {
				if len(r.Errors) != 0 || len(r.Aggregations) != 1 || r.Aggregations[0].Function != function {
					t.Fatalf("%s: aggregate identity lost: %+v errors %v", query, r.Aggregations, r.Errors)
				}
				if alias == "" && (r.Aggregations[0].Column != "" || r.Dataflow == nil || r.Dataflow.Complete || r.Dataflow.Stages[0].Effect != "opaque" || r.Aggregations[0].BindingID != "") {
					t.Errorf("%s: invented builtin output: %+v flow %+v", query, r.Aggregations, r.Dataflow)
				}
				if alias != "" && r.Aggregations[0].Column != "Metric" {
					t.Errorf("%s: lost explicit output: %+v", query, r.Aggregations)
				}
			}
		}
	}
}

func TestLowercaseAggregateSymbolsRetainOutput(t *testing.T) {
	for _, test := range []struct{ function, column string }{{"sum", "sum_Value"}, {"count", "count_"}, {"make_bag", "bag_Value"}} {
		r := ExtractConditions(`T | summarize ` + test.function + `(Value)`)
		if len(r.Errors) != 0 || len(r.Aggregations) != 1 || r.Aggregations[0].Function != test.function || r.Aggregations[0].Column != test.column || r.Dataflow == nil || !r.Dataflow.Complete {
			t.Errorf("%s: %+v errors %v", test.function, r.Aggregations, r.Errors)
		}
	}
}
