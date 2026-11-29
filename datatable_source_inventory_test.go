package kql

import (
	"context"
	"strings"
	"testing"
)

// datatable creates rows in the query, not a physical DatatableResult table:
// https://learn.microsoft.com/en-us/kusto/query/datatable-operator
func TestDatatableSourceInventory(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`datatable(X:long)[1,2] | where X==1`, nil},
		{`datatable /*c*/ (X:long)[1] | union DatatableResult`, []string{"DatatableResult"}},
		{"datatable // comment\n (X:long)[1] | union DatatableResult", []string{"DatatableResult"}},
		{`DatatableResult | union (datatable /*c*/ (X:long)[1]) | where X==1`, []string{"DatatableResult"}},

		{`datatable(X:dynamic)[dynamic({"nested":[1,2]})] | union DatatableResult | where X!=dynamic(null)`, []string{"DatatableResult"}},
		{`DatatableResult | join (datatable(Id:long)[1]) on Id`, []string{"DatatableResult"}},
		{`my_datatable | union (datatable(X:long)[1]) | where X==1`, []string{"my_datatable"}},
		{`datatable(X:long)[1] | union ['Data' 'tableResult'] | where X==1`, []string{"DatatableResult"}},
		{`datatable(X:long)[1] | union table("DatatableResult") | where X==1`, []string{"DatatableResult"}},

		{`Logs | union (datatable(X:long)[1,2]) | where X==1`, []string{"Logs"}},
		{`datatable(X:long)[1] | union DatatableResult | where X==1`, []string{"DatatableResult"}},
		{`DatatableResult | union (datatable(X:long)[1]) | where X==1`, []string{"DatatableResult"}},
		{`Logs | join (datatable(Id:long,X:string)[1,"x"]) on Id`, []string{"Logs"}},
		{`let R=materialize(datatable(X:long)[1]); Logs | union R | where X==1`, []string{"Logs"}},
		{`let n=toscalar(datatable(X:long)[1] | count); Logs | where X==n`, []string{"Logs"}},
		{`database("D").DatatableResult | where X==1`, []string{"DatatableResult"}},
		{`['DatatableResult'] | where X==1`, []string{"DatatableResult"}},
		{`datatable(X:string)["DatatableResult ] [ 源"] | union database("D").['A B'] | where X=="x"`, []string{"A B"}},
		{`datatable(X:string)["a" "b"] | union _dyn | where X=="ab"`, []string{"_dyn"}},
		{`let n=toscalar(SourceA | count); datatable(X:long)[1] | union DatatableResult | where X==n`, []string{"SourceA", "DatatableResult"}},
	} {
		t.Run(tc.query, func(t *testing.T) { assertShortSourceAPIs(t, tc.query, tc.want) })
	}
}

func TestDatatableSourceInventoryLimitsAndRecovery(t *testing.T) {
	q := `datatable(X:long)[1] | union DatatableResult | where X==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, limits)} {
		if len(r.Errors) == 0 || len(r.DataSources) != 0 {
			t.Fatalf("resource failure leaked inventory: %+v", r)
		}
	}
	if r := AnalyzeQueryContext(ctx, q); len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("canceled semantic inventory: %+v", r)
	}
	for _, q := range []string{`datatable /* unterminated`, `datatable(X:long)[1`, `datatable(X:string)["unterminated]`} {
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed constructor accepted: %+v", r)
			}
			for _, name := range r.DataSources {
				if name == "DatatableResult" {
					t.Fatalf("surrogate leaked during recovery: %+v", r)
				}
			}
		}
	}
	for _, kind := range []string{"items", "bytes"} {
		limits := defaultParseLimits()
		if kind == "items" {
			limits.maxMetadataItems = 1
		} else {
			limits.maxMetadataBytes = 1
		}
		budget, stop := newParseBudget(context.Background(), limits)
		func() {
			defer stop()
			defer func() {
				v := recover()
				if v == nil || !strings.Contains(parseFailure(v).Error(), "metadata") {
					t.Errorf("expected bounded metadata rejection, got %v", v)
				}
			}()
			authoredDataSourcePatterns(q, budget)
		}()
	}
}
