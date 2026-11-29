package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestQualifiedWithsourcePathsPreserveSourceAndCondition(t *testing.T) {
	cases := []struct {
		name   string
		query  string
		source string
	}{
		{"reserved lowercase", "database('d').withsource | where X == 1", "withsource"},
		{"underscore identifier", "database('d').with_source | where X == 1", "with_source"},
		{"mixed case identifier", "database('d').WithSource | where X == 1", "WithSource"},
		{"quoted reserved identifier", "database('d').['withsource'] | where X == 1", "withsource"},
		{"kind special identifier", "database('d').kind | where X == 1", "kind"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for name, parse := range map[string]func(string) *ParseResult{
				"public":  ExtractConditions,
				"context": func(q string) *ParseResult { return ExtractConditionsContext(context.Background(), q) },
			} {
				result := parse(tc.query)
				if len(result.Errors) != 0 {
					t.Fatalf("%s errors: %v", name, result.Errors)
				}
				if !reflect.DeepEqual(result.DataSources, []string{tc.source}) {
					t.Errorf("%s sources = %q, want [%q]", name, result.DataSources, tc.source)
				}
				if len(result.Conditions) != 1 || result.Conditions[0].Field != "X" {
					t.Errorf("%s conditions = %#v, want field X", name, result.Conditions)
				}
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatalf("marshal: %v", err)
				}
				var decoded ParseResult
				if err := json.Unmarshal(encoded, &decoded); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if !reflect.DeepEqual(decoded.DataSources, result.DataSources) || !reflect.DeepEqual(decoded.Conditions, result.Conditions) {
					t.Errorf("%s JSON changed sources/conditions: %#v", name, decoded)
				}
			}
		})
	}
}

func TestQualifiedWithsourceRootJoinAndSemanticInventory(t *testing.T) {
	root := ExtractConditions(`database('d').withsource`)
	if len(root.Errors) != 0 || !reflect.DeepEqual(root.DataSources, []string{"withsource"}) {
		t.Fatalf("root source = %+v", root)
	}

	query := `Logs | join (database('d').withsource | where Y == 1) on X`
	parsed := ExtractConditionsContext(context.Background(), query)
	if len(parsed.Errors) != 0 || len(parsed.Joins) != 1 || parsed.Joins[0].Subsearch == nil || !reflect.DeepEqual(parsed.Joins[0].Subsearch.DataSources, []string{"withsource"}) {
		t.Fatalf("join parse result = %+v", parsed)
	}
	data, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ParseResult
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Joins) != 1 || decoded.Joins[0].Subsearch == nil || !reflect.DeepEqual(decoded.Joins[0].Subsearch.DataSources, []string{"withsource"}) {
		t.Fatalf("join inventory changed after JSON: %+v", decoded)
	}

	semantic := AnalyzeQueryContext(context.Background(), query)
	if len(semantic.Errors) != 0 || len(semantic.Joins) != 1 || semantic.Joins[0].Subquery == nil || !reflect.DeepEqual(semantic.Joins[0].Subquery.DataSources, []string{"withsource"}) {
		t.Fatalf("semantic join result = %+v", semantic)
	}
	data, err = json.Marshal(semantic)
	if err != nil {
		t.Fatal(err)
	}
	var decodedSemantic SemanticQuery
	if err := json.Unmarshal(data, &decodedSemantic); err != nil {
		t.Fatal(err)
	}
	if len(decodedSemantic.Joins) != 1 || decodedSemantic.Joins[0].Subquery == nil || !reflect.DeepEqual(decodedSemantic.Joins[0].Subquery.DataSources, []string{"withsource"}) {
		t.Fatalf("semantic join inventory changed after JSON: %+v", decodedSemantic)
	}
}

func TestQualifiedForbiddenKeywordPathsRemainErrors(t *testing.T) {
	for _, query := range []string{"database('d').where", "database('d').dynamic", "foo.where"} {
		result := ExtractConditions(query)
		if len(result.Errors) == 0 || len(result.DataSources) != 0 {
			t.Errorf("%q result = %#v, want explicit error and no fabricated source", query, result)
		}
	}
}

func TestUnionParameterNormalizationIsScopedToHeaders(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  string
	}{
		{"qualified lowercase", "database('d').withsource | where X == 1", "database('d').withsource | where X == 1"},
		{"qualified underscore", "database('d').with_source | where X == 1", "database('d').with_source | where X == 1"},
		{"source identifier", "withsource | where X == 1", "withsource | where X == 1"},
		{"table substring", "my_withsource_table | where X == 1", "my_withsource_table | where X == 1"},
		{"literal", "T | where Message == 'withsource=Src'", "T | where Message == 'withsource=Src'"},
		{"comment", "T // withsource=Src\n| where X == 1", "T // withsource=Src\n| where X == 1"},
		{"union options", "union withsource=Src kind=outer isfuzzy=true T1, T2", "union T1, T2"},
		{"options with comments and unicode", "union /* café */ withsource=Src kind=outer T1 | where X == 1", "union /* café */ T1 | where X == 1"},
		{"comments around options", "union /* x */ withsource = Src /* y */ kind = outer\nT1,T2 | where X==1", "union /* x */ /* y */\nT1,T2 | where X==1"},
		{"comment between name and equals", "union withsource /* x */ = Src T1,T2", "union T1,T2"},
		{"trivia after equals", "union withsource= Src T1,T2", "union T1,T2"},
		{"comment after equals", "union withsource= /* x */ Src T1,T2", "union T1,T2"},
		{"bracketed source column", "union withsource=['Source Name'] T1,T2", "union T1,T2"},
		{"escaped bracketed source column", `union withsource = ['Source \'Name\''] T1,T2`, "union T1,T2"},
		{"kind trivia after equals", "union kind= /* x */ outer T1,T2", "union T1,T2"},
		{"nested union", "T | join (union withsource=Src T1, T2) on Id", "T | join (union T1, T2) on Id"},
		{"operator case", "UNION WITH_SOURCE=Src T1,T2", "UNION T1,T2"},
		{"missing equals stays", "union withsource T1,T2", "union withsource T1,T2"},
		{"comma does not separate options", "union withsource=Src, kind=outer T1,T2", "union withsource=Src, kind=outer T1,T2"},
		{"missing value stays", "union withsource= | where X == 1", "union withsource= | where X == 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeUnionParameters(tc.query); got != tc.want {
				t.Errorf("normalizeUnionParameters(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestUnionNormalizationKeepsAuthoredConditionSourceSpan(t *testing.T) {
	query := "union withsource=Src kind=outer T1,T2 | where OriginalField == 1"
	result := ExtractConditions(query)
	if len(result.Errors) != 0 {
		t.Fatalf("errors: %v", result.Errors)
	}
	if !reflect.DeepEqual(result.DataSources, []string{"T1", "T2"}) {
		t.Fatalf("sources = %q", result.DataSources)
	}
	if len(result.Conditions) != 1 || result.Conditions[0].Field != "OriginalField" {
		t.Fatalf("conditions = %#v", result.Conditions)
	}
	if strings.Contains(strings.Join(result.DataSources, " "), "Src") {
		t.Fatalf("union metadata leaked into source inventory: %q", result.DataSources)
	}
}

func TestUnionParameterCommentsDoNotConsumeFirstSource(t *testing.T) {
	for _, query := range []string{
		"union /* x */ withsource = Src /* y */ kind = outer\nT1,T2 | where OriginalField==1",
		"union withsource=Src /* y */ T1,T2 | where OriginalField==1",
		"union withsource /* x */ = Src T1,T2 | where OriginalField==1",
		"union withsource= Src T1,T2 | where OriginalField==1",
		"union withsource= /* c */ Src T1,T2 | where OriginalField==1",
		"union withsource /* c */ = /* d */ Src T1,T2 | where OriginalField==1",
		"union kind= outer T1,T2 | where OriginalField==1",
		"union kind= /* c */ outer T1,T2 | where OriginalField==1",
		"union withsource=['Source Name'] T1,T2 | where OriginalField==1",
		`union withsource = ['Source \'Name\''] T1,T2 | where OriginalField==1`,
		"union withsource= /* c */ ['Source \"Name\"'] T1,T2 | where OriginalField==1",
	} {
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || !reflect.DeepEqual(result.DataSources, []string{"T1", "T2"}) {
			t.Errorf("query %q: sources=%q errors=%q normalized=%q", query, result.DataSources, result.Errors, NormalizeQueryForDebug(query))
		}
		if len(result.Conditions) != 1 || result.Conditions[0].Field != "OriginalField" {
			t.Errorf("query %q: source-mapped conditions=%#v errors=%q", query, result.Conditions, result.Errors)
		}
		semantic := AnalyzeQuery(query)
		if len(semantic.Errors) != 0 || !reflect.DeepEqual(semantic.DataSources, []string{"T1", "T2"}) {
			t.Errorf("analyze %q: sources=%q errors=%q", query, semantic.DataSources, semantic.Errors)
		}
	}
}

func TestMalformedUnionOptionsAreDiagnosedWithoutInventingSources(t *testing.T) {
	for _, query := range []string{
		"union withsource= T1,T2 | where X==1",
		"union withsource= /* c */ | where X==1",
		"union withsource=Src kind= T1,T2 | where X==1",
		"union withsource=Src, kind=outer T1,T2 | where X==1",
	} {
		got := NormalizeQueryForDebug(query)
		header := query[:strings.Index(query, " | where")]
		if !strings.Contains(got, header) {
			t.Errorf("malformed header changed during normalization: %q => %q", query, got)
		}
		for name, result := range map[string][]string{
			"extract": ExtractConditions(query).Errors,
			"analyze": AnalyzeQuery(query).Errors,
		} {
			if len(result) == 0 {
				t.Errorf("%s accepted malformed header %q", name, query)
			}
		}
		parsed := ExtractConditions(query)
		if len(parsed.DataSources) != 0 {
			t.Errorf("malformed header invented sources for %q: %q", query, parsed.DataSources)
		}
	}
}

func TestUnionOptionWordsWithoutEqualsRemainSources(t *testing.T) {
	cases := []struct {
		query   string
		sources []string
	}{
		{"union kind", []string{"kind"}},
		{"union withsource", []string{"withsource"}},
		{"union with_source", []string{"with_source"}},
		{"union kind, T1", []string{"kind", "T1"}},
		{"T0 | union kind", []string{"T0", "kind"}},
		{"union withsource | where OriginalField==1", []string{"withsource"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			parsed := ExtractConditions(tc.query)
			if len(parsed.Errors) != 0 || !reflect.DeepEqual(parsed.DataSources, tc.sources) {
				t.Fatalf("ExtractConditions = sources %q, errors %q", parsed.DataSources, parsed.Errors)
			}
			encoded, err := json.Marshal(parsed)
			if err != nil {
				t.Fatal(err)
			}
			var decoded ParseResult
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded.DataSources, tc.sources) {
				t.Errorf("ParseResult JSON sources = %q, want %q", decoded.DataSources, tc.sources)
			}

			semantic := AnalyzeQuery(tc.query)
			if len(semantic.Errors) != 0 || !reflect.DeepEqual(semantic.DataSources, tc.sources) {
				t.Fatalf("AnalyzeQuery = sources %q, errors %q", semantic.DataSources, semantic.Errors)
			}
			encoded, err = json.Marshal(semantic)
			if err != nil {
				t.Fatal(err)
			}
			var decodedSemantic SemanticQuery
			if err := json.Unmarshal(encoded, &decodedSemantic); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decodedSemantic.DataSources, tc.sources) {
				t.Errorf("SemanticQuery JSON sources = %q, want %q", decodedSemantic.DataSources, tc.sources)
			}
		})
	}
}

func TestUnionParameterNormalizationRespectsLimitsAndCancellation(t *testing.T) {
	query := `union withsource=Src kind=outer T1,T2 | where OriginalField == 1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for name, result := range map[string]*ParseResult{
		"canceled": ExtractConditionsContext(ctx, query),
		"budget":   extractConditionsContext(context.Background(), query, parseLimits{maxInputBytes: 128 << 10, maxNestingDepth: 16, maxTokens: 4096, maxWork: 1, maxOutputItems: 4096, maxMetadataItems: 4096, maxMetadataBytes: 1 << 20}),
	} {
		if len(result.Errors) == 0 || len(result.DataSources) != 0 {
			t.Errorf("%s result retained partial source metadata: %+v", name, result)
		}
	}
}
