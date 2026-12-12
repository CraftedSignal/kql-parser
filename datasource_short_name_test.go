package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// T and t are ordinary distinct identifiers, not Boolean literals or private
// parser sentinels: https://learn.microsoft.com/en-us/kusto/query/schema-entities/tables
func TestDataSourcesShortAuthoredNamesPublic(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`T | where X==1`, []string{"T"}},
		{`t | where X==1`, []string{"t"}},
		{`['T'] | where X==1`, []string{"T"}},
		{`["t"] | where X==1`, []string{"t"}},
		{`table("T") | where X==1`, []string{"T"}},
		{`database("db").T | where X==1`, []string{"T"}},
		{`cluster("c").database("db").t | where X==1`, []string{"t"}},
		{`workspace("w").T | where X==1`, []string{"T"}},
		{`app("a").t | where X==1`, []string{"t"}},
		{`let Rows=T; Rows | where X==1`, []string{"T"}},
		{`let t=1; T | where X==t`, []string{"T"}},
		{`let T=Logs; T | where X==1`, []string{"Logs"}},
		{`let T=Logs; t | where X==1`, []string{"Logs", "t"}},
		{`Logs | union T,t | where X==1`, []string{"Logs", "T", "t"}},
		{`union T,t | where X==1`, []string{"T", "t"}},
		{`Logs | union withsource=t T | where X==1`, []string{"Logs", "T"}},
		{`U | join (T | where X==1) on Id`, []string{"U", "T"}},
		{`U | lookup (t | where X==1) on Id`, []string{"U", "t"}},
	} {
		t.Run(tc.query, func(t *testing.T) { assertShortSourceAPIs(t, tc.query, tc.want) })
	}
}

func assertShortSourceAPIs(t *testing.T, query string, want []string, allowScalarIncomplete ...bool) {
	t.Helper()
	for _, v := range []any{ExtractConditions(query), ExtractConditionsContext(context.Background(), query), AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			Errors      []string
			DataSources []string `json:"data_sources"`
		}
		if err = json.Unmarshal(data, &r); err != nil {
			t.Fatal(err)
		}
		allowed := len(allowScalarIncomplete) > 0 && allowScalarIncomplete[0] && len(r.Errors) == 1 && (strings.Contains(r.Errors[0], "unsupported scalar subquery dataflow:") || strings.Contains(r.Errors[0], "incomplete scalar subquery dataflow:"))
		if (len(r.Errors) > 0 && !allowed) || !reflect.DeepEqual(r.DataSources, want) {
			t.Errorf("query%s errors%v sources%v want%v", query, r.Errors, r.DataSources, want)
		}
	}
}

func TestDataSourcesShortNamesDoNotLeakFromOtherRoles(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`Logs | where t==true`, []string{"Logs"}},
		{`Logs | where T=="t"`, []string{"Logs"}},
		{`Logs | where Flag==bool(true)`, []string{"Logs"}},
		{`Logs | where Flag==bool(t)`, []string{"Logs"}}, // tolerated typed literal; no new truth assertion
		{`let flag=true; Logs | where Flag==flag`, []string{"Logs"}},
		{`let t=false; Logs | where Flag==t`, []string{"Logs"}},
		{`Logs | project t=X | where t==1`, []string{"Logs"}},
		{`Logs | union withsource=t Other | where X==1`, []string{"Logs", "Other"}},
		{`where X==1`, nil},
		{`| where X==1`, nil},
		{`union * | where X==1`, nil},
		{`Logs | lookup (union A,B) on Id`, []string{"Logs", "A", "B"}},
		{`{SourceTable} | where X==1`, []string{"SecurityEvent"}},
	} {
		t.Run(tc.query, func(t *testing.T) { assertShortSourceAPIs(t, tc.query, tc.want) })
	}
}

func TestDataSourcesShortNamesNestedAliases(t *testing.T) {
	for _, query := range []string{`let T=SourceA; Logs | join (t | where X==1) on Id`, `let ['T']=SourceA; Logs | join (t | where X==1) on Id`} {
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			assertShortSourceParseRoundTrip(t, r)
			assertDatasourceCaseLevels(t, r, [][]string{{"SourceA", "Logs", "t"}, {"t"}})
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
			assertShortSourceSemanticRoundTrip(t, r)
			assertSemanticDatasourceCaseLevels(t, r, [][]string{{"SourceA", "Logs", "t"}, {"t"}})
		}
	}
	for _, query := range []string{`let T=SourceA; Logs | join (T | where X==1) on Id`, `let ['T']=SourceA; Logs | join (['T'] | where X==1) on Id`} {
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			assertShortSourceParseRoundTrip(t, r)
			assertDatasourceCaseLevels(t, r, [][]string{{"SourceA", "Logs"}, {"SourceA"}})
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
			assertShortSourceSemanticRoundTrip(t, r)
			assertSemanticDatasourceCaseLevels(t, r, [][]string{{"SourceA", "Logs"}, {"SourceA"}})
		}
	}
}

func TestDataSourcesShortNamesRecoveryAndCancellation(t *testing.T) {
	for _, query := range []string{`['T' | where X==1`, `database("db").['t' | where X==1`} {
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed source accepted: %+v", r)
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed source analysis accepted: %+v", r)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := ExtractConditionsContext(ctx, `T | where X==1`); len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("canceled extraction: %+v", r)
	}
	if r := AnalyzeQueryContext(ctx, `t | where X==1`); len(r.Errors) == 0 || len(r.DataSources) != 0 {
		t.Fatalf("canceled analysis: %+v", r)
	}
	limits := defaultParseLimits()
	limits.maxWork = 0
	budget, stop := newParseBudget(context.Background(), limits)
	defer stop()
	func() {
		defer requireBudgetAbort(t, "work budget")
		extractPortableDataSourcesWithLets(`T | where X==1`, `T | where X==1`, nil, budget)
	}()
}

func assertShortSourceParseRoundTrip(t *testing.T, r *ParseResult) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err = json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.DataSources, decoded.DataSources) || len(r.Joins) != len(decoded.Joins) {
		t.Fatal("source inventory JSON changed")
	}
	if len(r.Joins) > 0 {
		assertShortSourceParseRoundTrip(t, r.Joins[0].Subsearch)
		if !reflect.DeepEqual(r.Joins[0].Subsearch.DataSources, decoded.Joins[0].Subsearch.DataSources) {
			t.Fatal("child source JSON changed")
		}
	}
}
func assertShortSourceSemanticRoundTrip(t *testing.T, r *SemanticQuery) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded SemanticQuery
	if err = json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.DataSources, decoded.DataSources) || len(r.Joins) != len(decoded.Joins) {
		t.Fatal("semantic source JSON changed")
	}
	if len(r.Joins) > 0 && !reflect.DeepEqual(r.Joins[0].Subquery.DataSources, decoded.Joins[0].Subquery.DataSources) {
		t.Fatal("semantic child source JSON changed")
	}
}

func hasErrorsOtherThanScalarSubquery(errors []string) bool {
	for _, err := range errors {
		if !strings.Contains(err, "unsupported scalar subquery dataflow:") && !strings.Contains(err, "incomplete scalar subquery dataflow:") {
			return true
		}
	}
	return false
}
