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

func TestTopLevelCommentWrappedSourceInventory(t *testing.T) {
	cases := []struct {
		name    string
		query   string
		sources []string
	}{
		{
			name:    "nested union through block-comment wrappers",
			query:   `( /* outer Ghost,Missing */ ((union A,B)) /* inner Ghost,Missing */ )`,
			sources: []string{"A", "B"},
		},
		{
			name:    "pipeline through block-comment wrappers",
			query:   `( /* outer Ghost,Missing */ ((A | where Value == 1)) /* inner Ghost,Missing */ )`,
			sources: []string{"A"},
		},
		{
			name:    "table through block-comment wrappers",
			query:   `( /* outer Ghost,Missing */ (A) /* inner Ghost,Missing */ )`,
			sources: []string{"A"},
		},
		{
			name: "line-comment control",
			query: `( // outer Ghost,Missing
 ((union A,B)) // inner Ghost,Missing
)`,
			sources: []string{"A", "B"},
		},
		{
			name:    "string decoy in wrapped pipeline",
			query:   `( /* outer Ghost,Missing */ (A | where Value == "union Ghost,Missing") /* inner Ghost,Missing */ )`,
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

func TestWrappedUnionInventoryInJoinSubquery(t *testing.T) {
	query := `T | join (union ( /* outer Ghost,Missing */ ((union A,B)) /* inner Ghost,Missing */ ), C) on Id`
	for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
		if len(result.Errors) != 0 || len(result.Joins) != 1 || result.Joins[0].Subsearch == nil || !reflect.DeepEqual(result.Joins[0].Subsearch.DataSources, []string{"A", "B", "C"}) {
			t.Errorf("extract join inventory=%+v", result)
		}
	}
	for _, result := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
		if len(result.Errors) != 0 || len(result.Joins) != 1 || result.Joins[0].Subquery == nil || !reflect.DeepEqual(result.Joins[0].Subquery.DataSources, []string{"A", "B", "C"}) {
			t.Errorf("analyze join inventory=%+v", result)
		}
	}
}

func TestTopLevelCommentWrappedInventoryMalformedAndResourceBounds(t *testing.T) {
	malformed := `( /* outer Ghost,Missing */ ((union A,B))`
	for name, result := range map[string]struct {
		sources []string
		errors  []string
	}{
		"extract": {ExtractConditions(malformed).DataSources, ExtractConditions(malformed).Errors},
		"analyze": {AnalyzeQuery(malformed).DataSources, AnalyzeQuery(malformed).Errors},
	} {
		if len(result.errors) == 0 {
			t.Errorf("%s accepted malformed wrapper", name)
		}
		for _, source := range result.sources {
			if source == "Ghost" || source == "Missing" {
				t.Errorf("%s included a comment decoy source: %q", name, result.sources)
			}
		}
	}

	const query = `( /* outer Ghost,Missing */ ((union A,B)) /* inner Ghost,Missing */ )`
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled extraction returned partial inventory: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled analysis returned partial inventory: %+v", result)
	}
	limits := defaultParseLimits()
	limits.maxWork = 1
	if result := extractConditionsContext(context.Background(), query, limits); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("work-limited extraction returned partial inventory: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); len(result.Errors) == 0 || len(result.DataSources) != 0 {
		t.Fatalf("work-limited analysis returned partial inventory: %+v", result)
	}

	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	got := extractDataSourcesFromQuery(query, nil, b)
	used := b.work
	cancel()
	if !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("bounded recursive inventory=%q", got)
	}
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
					t.Errorf("exact source-inventory budget rejected: %v", got)
				}
				if tc.want != "" && (got == nil || !strings.Contains(parseFailure(got).Error(), tc.want)) {
					t.Errorf("one-short source-inventory budget did not reject: %v", got)
				}
			}()
			if result := extractDataSourcesFromQuery(query, nil, budget); tc.want == "" && !reflect.DeepEqual(result, []string{"A", "B"}) {
				t.Errorf("exact budget inventory=%q", result)
			}
		}()
		cancel()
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

func TestNestedUnionUnicodeSourcesDoNotLeakNormalizedAliases(t *testing.T) {
	cases := []struct {
		name    string
		query   string
		sources []string
	}{
		{
			name:    "qualified bracketed unicode",
			query:   `union (union database("D").['B É']), C`,
			sources: []string{"B É", "C"},
		},
		{
			name:    "quoted unicode",
			query:   `union (union ['Å A'], database("D").['B É']), C`,
			sources: []string{"Å A", "B É", "C"},
		},
		{
			name:    "double quoted unicode identity",
			query:   `union (union database("D").["B É"]), C`,
			sources: []string{"B É", "C"},
		},
		{
			name:    "authored underscore alias remains distinct",
			query:   `union (union database("D").['B É'], _B___), C`,
			sources: []string{"B É", "_B___", "C"},
		},
		{
			name:    "quoted unicode with let and dynamic leg",
			query:   `let U = database("D").['B É']; union (union U,_dyn), C`,
			sources: []string{"B É", "_dyn", "C"},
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
			r := ExtractConditions(tc.query)
			check("extract", r, r.Errors)
			r = ExtractConditionsContext(context.Background(), tc.query)
			check("extract context", r, r.Errors)
			s := AnalyzeQuery(tc.query)
			check("analyze", s, s.Errors)
			s = AnalyzeQueryContext(context.Background(), tc.query)
			check("analyze context", s, s.Errors)
		})
	}
}

func TestNestedUnicodeSourceInJoinKeepsMappedOwnership(t *testing.T) {
	query := `T0 | join (database("D").['B É'] | where X == 1) on Key`
	for _, result := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
		assertDatasourceCaseLevels(t, result, [][]string{{"T0", "B É"}, {"B É"}})
		assertShortSourceParseRoundTrip(t, result)
		if len(result.Errors) != 0 || len(result.Joins) != 1 || len(result.Joins[0].Subsearch.Conditions) != 1 || result.Joins[0].Subsearch.Conditions[0].Field != "X" {
			t.Fatalf("mapped join source/condition changed: %+v", result)
		}
	}
	for _, result := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
		assertSemanticDatasourceCaseLevels(t, result, [][]string{{"T0", "B É"}, {"B É"}})
		data, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var decoded SemanticQuery
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		assertSemanticDatasourceCaseLevels(t, &decoded, [][]string{{"T0", "B É"}, {"B É"}})
	}
}

func TestNestedUnicodeSourceAliasBudgetAndMalformedRecovery(t *testing.T) {
	query := `union (union database("D").['B É']), C`
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, result := range []*ParseResult{extractConditionsContext(context.Background(), query, limits)} {
		if len(result.Errors) == 0 || len(result.DataSources) != 0 {
			t.Fatalf("partial source inventory after budget exhaustion: %+v", result)
		}
	}
	semantic := analyzeQueryContext(context.Background(), query, limits)
	if len(semantic.Errors) == 0 || len(semantic.DataSources) != 0 {
		t.Fatalf("partial semantic source inventory after budget exhaustion: %+v", semantic)
	}

	malformed := `union (union database("D").['B É']),`
	for _, result := range []*ParseResult{ExtractConditions(malformed), ExtractConditionsContext(context.Background(), malformed)} {
		if len(result.Errors) == 0 {
			t.Fatalf("malformed nested source accepted: %+v", result)
		}
		for _, source := range result.DataSources {
			if source == "_B___" {
				t.Fatalf("malformed nested source leaked normalized alias: %+v", result)
			}
		}
	}
}
