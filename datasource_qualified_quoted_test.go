package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Entity names may contain spaces, dots and dashes and are referenced using
// brackets even when qualified: https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestQualifiedQuotedSourceInventory(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{`database("D").['A B'] | where X==1`, []string{"A B"}},
		{`database("D").["A B"] | where X==1`, []string{"A B"}},
		{`let n=toscalar(SourceA | count); database("D").['A B'] | where X==n`, []string{"SourceA", "A B"}},
		{`let n=toscalar(database("D").['A B'] | count); Logs | where X==n`, []string{"A B", "Logs"}},
		{`let R=materialize(database("D").['A B']); R | where X==2`, []string{"A B"}},
		{`let n=toscalar(SourceA | count); database("D").['A' ' B'] | union _dyn | where X==n`, []string{"SourceA", "A B", "_dyn"}},
		{"// leading comment\ndatabase(\"D\").['A B'] | where X==1", []string{"A B"}},
		{"database(\"D\").['A' // compound comment\n ' B'] | where X==1", []string{"A B"}},
		{`database("D").['A B'] | union database("D").['a b'] | where X==1`, []string{"A B", "a b"}},
		{`let label="_A_B_"; database("D").['A B'] | where X==label`, []string{"A B"}},
		{`cluster("C").database("D").['A-B'] | where X==1`, []string{"A-B"}},
		{`workspace("W").['A.B'] | where X==1`, []string{"A.B"}},
		{`app("A").['A B'] | where X==1`, []string{"A B"}},
		{`database("D").['A' ' B'] | where X==1`, []string{"A B"}},
		{`database("D").['A\u0020B'] | where X==1`, []string{"A B"}},
		{`database("D").['Ä B'] | where X==1`, []string{"Ä B"}},
		{`database("D").['where'] | where X==1`, []string{"where"}},
		{`let ['A B']=SourceA; database("D").['A B'] | where X==1`, []string{"SourceA", "A B"}},
		{`Logs | union database("D").['A B'] | where X==1`, []string{"Logs", "A B"}},
		{`union database("D").['A B'],database("D").['A-B'] | where X==1`, []string{"A B", "A-B"}},
		{`database("D").['A B'] | union _A_B_ | where X==1`, []string{"A B", "_A_B_"}},
		{`_A_B_ | union database("D").['A B'] | where X==1`, []string{"_A_B_", "A B"}},
		{`database("D").['A' ' B'] | union _dyn | where X==1`, []string{"A B", "_dyn"}},
		{`_dyn | union database("D").['A' ' B'] | where X==1`, []string{"_dyn", "A B"}},
		{`database("D").['A B'] | join (_A_B_ | where X==1) on Id`, []string{"A B", "_A_B_"}},
		{`Logs | join (database("D").['A B'] | where X==1) on Id`, []string{"Logs", "A B"}},
		{`['A B'] | where X==1`, []string{"A B"}},
		{`Logs | where obj['A B']=="x"`, []string{"Logs"}},
		{`Logs | project ['A B']=X | where ['A B']==1`, []string{"Logs"}},
	} {
		t.Run(tc.query, func(t *testing.T) {
			allow := strings.Contains(tc.query, "let n=toscalar(") && strings.Contains(tc.query, "where X==n")
			assertShortSourceAPIs(t, tc.query, tc.want, allow)
		})
	}
}

func TestQualifiedQuotedSourceChildInventory(t *testing.T) {
	q := `Logs | join (database("D").['A B'] | where X==1) on Id`
	for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
		assertDatasourceCaseLevels(t, r, [][]string{{"Logs", "A B"}, {"A B"}})
		assertShortSourceParseRoundTrip(t, r)
	}
	for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
		assertSemanticDatasourceCaseLevels(t, r, [][]string{{"Logs", "A B"}, {"A B"}})
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var decoded SemanticQuery
		if err = json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(r.Joins[0].Subquery.DataSources, decoded.Joins[0].Subquery.DataSources) {
			t.Fatal("child JSON inventory changed")
		}
	}
}

func TestQualifiedQuotedSourceInventoryLimitsAndRecovery(t *testing.T) {
	q := `database("D").['A B'] | where X==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, q), extractConditionsContext(context.Background(), q, parseLimits{maxInputBytes: 128 << 10, maxNestingDepth: 16, maxTokens: 4096, maxWork: 1, maxOutputItems: 4096, maxMetadataItems: 4096, maxMetadataBytes: 1 << 20})} {
		if len(r.Errors) == 0 || len(r.DataSources) > 0 || len(r.DataSourcePatterns) > 0 {
			t.Fatalf("partial source inventory after resource failure: %+v", r)
		}
	}
	if r := AnalyzeQueryContext(ctx, q); len(r.Errors) == 0 || len(r.DataSources) > 0 {
		t.Fatalf("canceled semantic inventory: %+v", r)
	}
	for _, kind := range []string{"items", "bytes"} {
		limits := defaultParseLimits()
		if kind == "items" {
			limits.maxMetadataItems = 3
		} else {
			limits.maxMetadataBytes = 1
		}
		budget, stop := newParseBudget(context.Background(), limits)
		func() {
			defer stop()
			defer func() {
				if v := recover(); v == nil || !strings.Contains(parseFailure(v).Error(), "metadata") {
					t.Errorf("expected metadata rejection, got %v", v)
				}
			}()
			authoredDataSourcePatterns(q, budget)
		}()
	}
	malformed := `database("D").['A B' | where X==1`
	for _, r := range []*ParseResult{ExtractConditions(malformed), ExtractConditionsContext(context.Background(), malformed)} {
		if len(r.Errors) == 0 {
			t.Fatalf("malformed source accepted: %+v", r)
		}
	}
	for _, r := range []*SemanticQuery{AnalyzeQuery(malformed), AnalyzeQueryContext(context.Background(), malformed)} {
		if len(r.Errors) == 0 {
			t.Fatalf("malformed semantic source accepted: %+v", r)
		}
	}
}
