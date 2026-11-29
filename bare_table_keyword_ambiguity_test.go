package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestCompleteBareTableSourcesAreNotKeywordConditions(t *testing.T) {
	cases := []struct {
		query   string
		sources []string
	}{
		{`SecurityEvent`, []string{"SecurityEvent"}},
		{`DatatableResult`, []string{"DatatableResult"}},
		{`["SecurityEvent"]`, []string{"SecurityEvent"}},
		{`['DatatableResult']`, []string{"DatatableResult"}},
		{`['where']`, []string{"where"}},
		{`malware`, []string{"malware"}},
	}
	apis := []struct {
		name string
		call func(string) any
	}{
		{"extract", func(query string) any { return ExtractConditions(query) }},
		{"extract context", func(query string) any { return ExtractConditionsContext(context.Background(), query) }},
		{"analyze", func(query string) any { return AnalyzeQuery(query) }},
		{"analyze context", func(query string) any { return AnalyzeQueryContext(context.Background(), query) }},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, api := range apis {
				t.Run(api.name, func(t *testing.T) {
					encoded, err := json.Marshal(api.call(tc.query))
					if err != nil {
						t.Fatal(err)
					}
					var got struct {
						Errors      []string    `json:"errors"`
						Conditions  []Condition `json:"conditions"`
						DataSources []string    `json:"data_sources"`
					}
					if err := json.Unmarshal(encoded, &got); err != nil {
						t.Fatal(err)
					}
					if len(got.Errors) != 0 || len(got.Conditions) != 0 || !reflect.DeepEqual(got.DataSources, tc.sources) {
						t.Fatalf("bare table was treated as a keyword or lost its source: %s", encoded)
					}
				})
			}
		})
	}
}

func TestBareTableKeywordRulePreservesExplicitAndMalformedSearch(t *testing.T) {
	for _, query := range []string{`search "malware"`, `SecurityEvent | search "malware"`} {
		result := ExtractConditions(query)
		for _, condition := range result.Conditions {
			if condition.Field == "_keyword_" {
				t.Fatalf("explicit KQL search became a generic keyword condition: %+v", result)
			}
		}
		if len(result.Errors) != 0 || len(searchLeaves(result.Expression)) != 1 {
			t.Fatalf("explicit KQL search was not preserved: %+v", result)
		}
	}

	result := ExtractConditions(`malware found in process`)
	if len(result.Errors) == 0 || !containsString(result.Errors, portableKeywordExtractionNote) || len(result.Conditions) != 1 || result.Conditions[0].Field != "_keyword_" || result.Conditions[0].Value != "malware found in process" {
		t.Fatalf("malformed/prose fallback changed: %+v", result)
	}
}

func TestBareTableKeywordRuleHonorsCancellationAndWorkBudget(t *testing.T) {
	query := `SecurityEvent`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled extraction returned partial table metadata: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 || len(result.DataSources) != 0 {
		t.Fatalf("canceled semantic analysis returned partial table metadata: %+v", result)
	}

	limits := defaultParseLimits()
	limits.maxWork = 0
	if result := extractConditionsContext(context.Background(), query, limits); len(result.Errors) == 0 || len(result.Conditions) != 0 || len(result.DataSources) != 0 {
		t.Fatalf("work-limited extraction returned partial table metadata: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); len(result.Errors) == 0 || len(result.Conditions) != 0 || len(result.DataSources) != 0 {
		t.Fatalf("work-limited semantic analysis returned partial table metadata: %+v", result)
	}
}

func TestBareTableKeywordRulePreservesMappedAndWildcardSources(t *testing.T) {
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	mapped := newKQLMappedSource(`malware`, budget)
	result := extractConditionsSource(kqlExtractionSource{Authored: `malware`, Mapped: mapped}, budget)
	if len(result.Errors) != 0 || len(result.Conditions) != 0 || !reflect.DeepEqual(result.DataSources, []string{"malware"}) {
		t.Fatalf("mapped bare table source changed: %+v", result)
	}

	for _, apiResult := range []any{
		ExtractConditions(`union Malware*`),
		ExtractConditionsContext(context.Background(), `union Malware*`),
		AnalyzeQuery(`union Malware*`),
		AnalyzeQueryContext(context.Background(), `union Malware*`),
	} {
		encoded, err := json.Marshal(apiResult)
		if err != nil {
			t.Fatal(err)
		}
		var restored struct {
			Errors             []string    `json:"errors"`
			Conditions         []Condition `json:"conditions"`
			DataSources        []string    `json:"data_sources"`
			DataSourcePatterns []string    `json:"data_source_patterns"`
		}
		if err := json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		if len(restored.Errors) != 0 || len(restored.Conditions) != 0 || len(restored.DataSources) != 0 || !reflect.DeepEqual(restored.DataSourcePatterns, []string{"Malware*"}) {
			t.Fatalf("wildcard selector was treated as a keyword or lost: %s", encoded)
		}
	}
}

func TestInvalidBareTableSourcesAreDiagnosed(t *testing.T) {
	for _, query := range []string{
		`malware*`, `*A`, `A*`, `['']`, `true`, `false`, `1`, `42`,
		`database("d").true`, `database("d").['']`, `foo.['']`, `foo.[""]`,
		`foo.['T']`, `foo.['1']`, `foo.['*']`, `foo.['true']`,
	} {
		t.Run(query, func(t *testing.T) {
			for _, api := range []struct {
				name string
				call func(string) any
			}{
				{"extract", func(query string) any { return ExtractConditions(query) }},
				{"extract context", func(query string) any { return ExtractConditionsContext(context.Background(), query) }},
				{"analyze", func(query string) any { return AnalyzeQuery(query) }},
				{"analyze context", func(query string) any { return AnalyzeQueryContext(context.Background(), query) }},
			} {
				t.Run(api.name, func(t *testing.T) {
					encoded, err := json.Marshal(api.call(query))
					if err != nil {
						t.Fatal(err)
					}
					var got struct {
						Errors             []string    `json:"errors"`
						Conditions         []Condition `json:"conditions"`
						DataSources        []string    `json:"data_sources"`
						DataSourcePatterns []string    `json:"data_source_patterns"`
					}
					if err := json.Unmarshal(encoded, &got); err != nil {
						t.Fatal(err)
					}
					if len(got.Errors) == 0 || len(got.Conditions) != 0 || len(got.DataSources) != 0 || len(got.DataSourcePatterns) != 0 {
						t.Fatalf("invalid bare table was silently accepted or fabricated metadata: %s", encoded)
					}
				})
			}
		})
	}
}

func TestQuotedLiteralLikeBareTableNamesRemainExactSources(t *testing.T) {
	for query, want := range map[string]string{
		`['1']`: `1`, `['true']`: `true`,
		`database('d').['Quoted Table']`: `Quoted Table`,
		`database('d').['1']`:            `1`,
		`database('d').['true']`:         `true`,
	} {
		for _, result := range []any{
			ExtractConditions(query),
			ExtractConditionsContext(context.Background(), query),
			AnalyzeQuery(query),
			AnalyzeQueryContext(context.Background(), query),
		} {
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors      []string    `json:"errors"`
				Conditions  []Condition `json:"conditions"`
				DataSources []string    `json:"data_sources"`
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) != 0 || len(got.Conditions) != 0 || !reflect.DeepEqual(got.DataSources, []string{want}) {
				t.Fatalf("quoted literal-like source changed: %s", encoded)
			}
		}
	}
}

func TestBareTableSourcesAllowTrailingStatementTerminator(t *testing.T) {
	for query, want := range map[string]string{
		`T;`:                        `T`,
		`['Quoted Table'];`:         `Quoted Table`,
		`database("d").T;`:          `T`,
		`database("d").['Quoted'];`: `Quoted`,
		"T; // trailing comment\n":  `T`,
	} {
		for _, result := range []any{
			ExtractConditions(query),
			ExtractConditionsContext(context.Background(), query),
			AnalyzeQuery(query),
			AnalyzeQueryContext(context.Background(), query),
		} {
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors      []string    `json:"errors"`
				Conditions  []Condition `json:"conditions"`
				DataSources []string    `json:"data_sources"`
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) != 0 || len(got.Conditions) != 0 || !reflect.DeepEqual(got.DataSources, []string{want}) {
				t.Fatalf("valid trailing statement terminator changed source: %s", encoded)
			}
		}
	}
}

func TestBareTableSourceTerminatorDoesNotHideExtraTokens(t *testing.T) {
	for _, query := range []string{`A*;`, `T;;`, `T; 42`, `T; | where x==1`} {
		result := ExtractConditions(query)
		if len(result.Errors) == 0 {
			t.Fatalf("invalid root selector or extra tokens were accepted: %q: %+v", query, result)
		}
		if (query == `A*;` || query == `T;;`) && len(result.DataSources) != 0 {
			t.Fatalf("invalid normalized selector was reported as an exact source: %q: %+v", query, result)
		}
	}
}

func TestCaseDistinctKeywordLikeNamesRemainTables(t *testing.T) {
	for query, want := range map[string]string{
		`Count`: `Count`, `Datatable`: `Datatable`, `True`: `True`, `False`: `False`,
		`Parse`: `Parse`, `Take`: `Take`, `Top`: `Top`, `database('d').Count`: `Count`,
		`count`: `count`, `take`: `take`, `top`: `top`, `parse`: `parse`,
		`Dynamic`: `Dynamic`, `String`: `String`, `Int`: `Int`, `Long`: `Long`, `dYnamic`: `dYnamic`,
		`database('d').Dynamic`: `Dynamic`, `database('d').String`: `String`,
		`database('d').dYnamic`: `dYnamic`,
		`AS`:                    `AS`, `DYNAMIC`: `DYNAMIC`, `database('d').DYNAMIC`: `DYNAMIC`,
		`database('d').AS`: `AS`,
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || !reflect.DeepEqual(result.DataSources, []string{want}) {
			t.Fatalf("case-distinct identifier was not kept as the exact table name: %q: %+v", query, result)
		}
	}
}

func TestUnquotedTypeKeywordsAreNotBareTableIdentities(t *testing.T) {
	for _, name := range []string{`dynamic`, `string`, `int`, `long`, `datetime`, `real`, `timespan`} {
		t.Run(name, func(t *testing.T) {
			result := ExtractConditions(name)
			if len(result.Errors) == 0 || len(result.DataSources) != 0 {
				t.Fatalf("unquoted type keyword was accepted as a table identity: %+v", result)
			}
		})
	}

	for query, want := range map[string]string{
		`['dynamic']`: `dynamic`, `['string']`: `string`, `['int']`: `int`, `['long']`: `long`,
		`['datetime']`: `datetime`, `['real']`: `real`, `['timespan']`: `timespan`,
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || !reflect.DeepEqual(result.DataSources, []string{want}) {
			t.Fatalf("quoted type name was not kept as an exact source: %q: %+v", query, result)
		}
	}
}

func TestNonIdentifierKustoKeywordsAreNotBareTableIdentities(t *testing.T) {
	names := strings.Fields(kustoNonIdentifierKeywordCorpus)
	if len(names) != 147 {
		t.Fatalf("official non-identifier keyword corpus changed: got %d entries, want 147", len(names))
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			result := ExtractConditions(name)
			if len(result.Errors) == 0 || len(result.Conditions) != 0 || len(result.DataSources) != 0 {
				t.Fatalf("non-identifier keyword was accepted as a table identity: %+v", result)
			}
		})
	}

	for query, want := range map[string]string{
		`['as']`: `as`, `['where']`: `where`, `['dynamic']`: `dynamic`,
		`database('d').['as']`: `as`, `database('d').['dynamic']`: `dynamic`,
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || !reflect.DeepEqual(result.DataSources, []string{want}) {
			t.Fatalf("quoted keyword name was not kept as an exact source: %q: %+v", query, result)
		}
	}
}

func TestQualifiedPathKeywordTerminalsFollowKustoRules(t *testing.T) {
	for _, query := range []string{`database('d').where`, `database('d').dynamic`, `foo.where`} {
		result := ExtractConditions(query)
		if len(result.Errors) == 0 || len(result.DataSources) != 0 {
			t.Fatalf("qualified non-identifier keyword was accepted as a source: %q: %+v", query, result)
		}
	}

	for query, want := range map[string]string{
		`database('d').kind`:        `kind`,
		`database('d').count`:       `count`,
		`database('d').parse`:       `parse`,
		`database('d').['where']`:   `where`,
		`database('d').['dynamic']`: `dynamic`,
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || len(result.Conditions) != 0 || !reflect.DeepEqual(result.DataSources, []string{want}) {
			t.Fatalf("valid qualified path terminal changed: %q: %+v", query, result)
		}
	}
}

func TestNormalizedAwayWildcardsDoNotBecomeCaseDistinctSources(t *testing.T) {
	cases := []struct {
		query  string
		absent []string
	}{
		{`True* | where x == 1`, []string{"True"}},
		{`Count* | where x == 1`, []string{"Count"}},
		{`Datatable* | count`, []string{"Datatable"}},
		{`T | join kind=inner (True* | where x == 1) on x`, []string{"True"}},
		{`let L = Count* | where x == 1; L | count`, []string{"Count"}},
		{`T | union Datatable*`, []string{"Datatable"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, result := range []any{
				ExtractConditions(tc.query),
				ExtractConditionsContext(context.Background(), tc.query),
				AnalyzeQuery(tc.query),
				AnalyzeQueryContext(context.Background(), tc.query),
			} {
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					DataSources []string `json:"data_sources"`
				}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
				for _, forbidden := range tc.absent {
					if containsString(got.DataSources, forbidden) {
						t.Fatalf("normalized-away wildcard fabricated exact source %q: %s", forbidden, encoded)
					}
				}
			}
		})
	}
}
