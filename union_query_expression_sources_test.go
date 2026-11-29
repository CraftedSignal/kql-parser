package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestUnionQueryExpressionSourcesAreInventoriedRecursively(t *testing.T) {
	cases := []struct {
		name    string
		query   string
		sources []string
	}{
		{
			name:    "nested union",
			query:   `union (union A,B), C`,
			sources: []string{"A", "B", "C"},
		},
		{
			name:    "nested union pipeline",
			query:   `union ((A | union B,C)), D`,
			sources: []string{"A", "B", "C", "D"},
		},
		{
			name:    "nested join pipeline",
			query:   `union (A | join (union B,C) on Key), D`,
			sources: []string{"A", "B", "C", "D"},
		},
		{
			name:    "direct parenthesized join source",
			query:   `T0 | join (union A,B) on Key`,
			sources: []string{"T0", "A", "B"},
		},
		{
			name:    "columns are not sources",
			query:   `union (A | where Value == "B" | project Column), C`,
			sources: []string{"A", "C"},
		},
		{
			name:    "union options and condition source",
			query:   `union withsource=Src kind=outer (union A,B), C | where OriginalField==1`,
			sources: []string{"A", "B", "C"},
		},
		{
			name:    "quoted and qualified sources",
			query:   `union (union ['A B'], database("D").C), ['D E']`,
			sources: []string{"A B", "C", "D E"},
		},
		{
			name:    "let source and nested static sources",
			query:   `let L = T0; union (union L,T1),T2`,
			sources: []string{"T0", "T1", "T2"},
		},
		{
			name:    "dynamic marker remains",
			query:   `union (union _dyn,T1),T2`,
			sources: []string{"_dyn", "T1", "T2"},
		},
		{
			name:    "comments around query expression",
			query:   `union (union A, /* inner */ B), C`,
			sources: []string{"A", "B", "C"},
		},
		{
			name:    "nested duplicate source keeps first occurrence",
			query:   `union (union A,A), A`,
			sources: []string{"A"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			check := func(name string, value any, errors []string) {
				t.Helper()
				data, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var restored struct {
					DataSources []string `json:"data_sources"`
				}
				if err := json.Unmarshal(data, &restored); err != nil {
					t.Fatal(err)
				}
				if len(errors) != 0 || !reflect.DeepEqual(restored.DataSources, tc.sources) {
					t.Errorf("%s sources=%q errors=%q; want %q", name, restored.DataSources, errors, tc.sources)
				}
			}
			parsed := ExtractConditions(tc.query)
			check("extract", parsed, parsed.Errors)
			parsed = ExtractConditionsContext(context.Background(), tc.query)
			check("extract context", parsed, parsed.Errors)
			semantic := AnalyzeQuery(tc.query)
			check("analyze", semantic, semantic.Errors)
			semantic = AnalyzeQueryContext(context.Background(), tc.query)
			check("analyze context", semantic, semantic.Errors)
		})
	}
}

func TestNestedUnionInventoryPreservesAuthoredCondition(t *testing.T) {
	query := `union withsource=Src kind=outer (union A,B), C | where OriginalField == 1`
	parsed := ExtractConditions(query)
	if len(parsed.Errors) != 0 || len(parsed.Conditions) != 1 {
		t.Fatalf("unexpected extraction: %+v", parsed)
	}
	if parsed.Conditions[0].Field != "OriginalField" || parsed.Conditions[0].Value != "1" {
		t.Fatalf("authored condition changed during source inventory: %+v", parsed.Conditions)
	}
	semantic := AnalyzeQuery(query)
	if len(semantic.Errors) != 0 || len(semantic.Conditions) != 1 || semantic.Conditions[0].Field != "OriginalField" {
		t.Fatalf("semantic condition changed during source inventory: %+v", semantic)
	}
}

func TestParenthesizedUnionInventoryUsesSharedBudgetAndCancellation(t *testing.T) {
	const query = `union (union A,B), C`
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	if got := extractDataSourcesFromQuery(query, nil, b); !reflect.DeepEqual(got, []string{"A", "B", "C"}) {
		cancel()
		t.Fatalf("recursive inventory = %q", got)
	}
	used := b.work
	cancel()
	for _, tc := range []struct {
		limit int
		want  string
	}{{used, ""}, {used - 1, "work budget"}} {
		limits := defaultParseLimits()
		limits.maxWork = tc.limit
		budget, cancel := newParseBudget(context.Background(), limits)
		func() {
			defer func() {
				got := recover()
				if tc.want == "" && got != nil {
					t.Errorf("exact budget rejected: %v", got)
				}
				if tc.want != "" && (got == nil || !strings.Contains(parseFailure(got).Error(), tc.want)) {
					t.Errorf("one-short budget did not reject: %v", got)
				}
			}()
			_ = extractDataSourcesFromQuery(query, nil, budget)
		}()
		cancel()
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	budget, cancel := newParseBudget(ctx, defaultParseLimits())
	defer cancel()
	defer func() {
		if got, ok := recover().(budgetAbort); !ok || !strings.Contains(got.err.Error(), "context canceled") {
			t.Fatalf("recursive inventory ignored cancellation: %v", got)
		}
	}()
	_ = extractDataSourcesFromQuery(query, nil, budget)
}

func TestNestedUnionRecoveryDoesNotInventUnionSource(t *testing.T) {
	query := `union (union A,), C`
	parsed := ExtractConditions(query)
	semantic := AnalyzeQuery(query)
	for name, result := range map[string]struct {
		sources []string
		errors  []string
	}{"extract": {parsed.DataSources, parsed.Errors}, "analyze": {semantic.DataSources, semantic.Errors}} {
		if len(result.errors) == 0 {
			t.Errorf("%s accepted malformed nested union", name)
		}
		for _, source := range result.sources {
			if strings.EqualFold(source, "union") {
				t.Errorf("%s fabricated union table source: %q", name, result.sources)
			}
		}
	}
}
