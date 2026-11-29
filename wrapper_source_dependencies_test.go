package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestWrapperSourceDependenciesPublic(t *testing.T) {
	cases := []struct {
		query           string
		exact, patterns []string
	}{
		{`let flag=bool(true); Logs | where Flag==flag`, []string{"Logs"}, nil},
		{`let n=(strlen(strcat("a","b"))+1); Logs | where N==n`, []string{"Logs"}, nil},
		{`let rows=materialize(SourceA | where X==1); rows | where Y==2`, []string{"SourceA"}, nil},
		{`let n=toscalar(SourceA | count); Logs | where N==n`, []string{"SourceA", "Logs"}, nil},
		{`let n=toscalar(1+2); Logs | where N==n`, []string{"Logs"}, nil},
		{`Logs | where N>toscalar(SourceA | count)`, []string{"Logs", "SourceA"}, nil},
		{`materialize(SourceA | where X==1) | where Y==2`, []string{"SourceA"}, nil},
		{`union materialize(SourceA | where X==1), Other`, []string{"SourceA", "Other"}, nil},
		{`let rows=materialize(union K*,Other); rows | where X==1`, []string{"Other"}, []string{"K*"}},
		{`let n=toscalar(union K*,Other | count); Logs | where N==n`, []string{"Other", "Logs"}, []string{"K*"}},
		{`let n=toscalar(materialize(SourceA | where X==1) | count); Logs | where N==n`, []string{"SourceA", "Logs"}, nil},
		{`let rows=materialize(database("D").SourceA | where X==1); rows | where Y==2`, []string{"SourceA"}, nil},
		{`bool | where X==1`, []string{"bool"}, nil},
		{`['bool'] | where X==1`, []string{"bool"}, nil},
		{`let n=toscalar(flag); Logs | where N==n`, []string{"Logs"}, nil},
		{`let flag=bool(true); let n=toscalar(flag); Logs | where N==n`, []string{"Logs"}, nil},
		{`let rows=SourceA; let n=toscalar(rows); Logs | where N==n`, []string{"SourceA", "Logs"}, nil},
		{`Logs | where Message=="toscalar(SourceA | count) materialize(union K*)"`, []string{"Logs"}, nil},
	}
	cases = append(cases, []struct {
		query           string
		exact, patterns []string
	}{
		{`let n=toscalar(SourceA | count); Logs | join (union K*,Other) on Id`, []string{"SourceA", "Logs", "Other"}, []string{"K*"}},
		{`search in (Logs,Other) "x" | where N>toscalar(SourceA | count)`, []string{"Logs", "Other", "SourceA"}, nil},
		{`let rows=materialize(union database("D*").K,K); rows | where X==1`, []string{"K"}, []string{`database("D*").K`}},
		{`let rows=materialize(union ['K*'],K*); rows | where X==1`, []string{"K*"}, []string{"K*"}},
		{`let rows=materialize(table("A B") | where X==1); rows | where Y==2`, []string{"A B"}, nil},
		{`let n=toscalar((SourceA | count)); Logs | where N==n`, []string{"SourceA", "Logs"}, nil},
		{`let rows=materialize(['源 A'] | where X==1); Logs | where N>toscalar(rows | count)`, []string{"源 A", "Logs"}, nil},
		{`let rows=SourceA; let flag=bool(true); Logs | join (rows | where Flag==flag) on Id`, []string{"SourceA", "Logs"}, nil},
		{`Logs | where N>strlen(tostring(toscalar(SourceA | count)))`, []string{"Logs", "SourceA"}, nil},
		{`Logs /* materialize(union Fake*) */ | where X==1`, []string{"Logs"}, nil},
		{`['materialize'] | where X==1`, []string{"materialize"}, nil},
		{`let n=toscalar(bool(true)); Logs | where Flag==n`, []string{"Logs"}, nil},
	}...)
	cases = append(cases, struct {
		query           string
		exact, patterns []string
	}{`let rows=materialize(union K*,Other); union A*,rows,Final`, []string{"Other", "Final"}, []string{"K*", "A*"}})
	cases = append(cases, struct {
		query           string
		exact, patterns []string
	}{`let rows=materialize((SourceA | join (Other) on Id)); rows | where X==1`, []string{"SourceA", "Other"}, nil})
	cases = append(cases, []struct {
		query           string
		exact, patterns []string
	}{
		{`let rows=materialize(T | where X==1); rows | where Y==2`, []string{"T"}, nil},
		{`let n=toscalar(T | count); t | where N==n`, []string{"T", "t"}, nil},
		{`let T=SourceA; let n=toscalar(T | count); t | where N==n`, []string{"SourceA", "t"}, nil},
		{`let n=toscalar(union T*,T,t | count); Logs | where N==n`, []string{"T", "t", "Logs"}, []string{"T*"}},
	}...)
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, result := range []any{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query), AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				b, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					DataSources []string `json:"data_sources"`
					Patterns    []string `json:"data_source_patterns"`
					Errors      []string `json:"errors"`
				}
				if err = json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				if len(got.Errors) > 0 || !reflect.DeepEqual(got.DataSources, tc.exact) || !reflect.DeepEqual(got.Patterns, tc.patterns) {
					t.Errorf("sources=%q patterns=%q errors=%q; want %q %q", got.DataSources, got.Patterns, got.Errors, tc.exact, tc.patterns)
				}
			}
		})
	}
}

func TestWrapperSourceDependenciesBudget(t *testing.T) {
	query := `let rows=materialize(union K*,Other); rows | where X==1`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, result := range []*ParseResult{ExtractConditionsContext(ctx, query), extractConditionsContext(context.Background(), query, parseLimits{maxInputBytes: 128 << 10, maxNestingDepth: 128, maxTokens: 4096, maxWork: 1, maxOutputItems: 4096, maxMetadataItems: 4096, maxMetadataBytes: 1 << 20})} {
		if len(result.Errors) == 0 || len(result.DataSources) != 0 || len(result.DataSourcePatterns) != 0 {
			t.Fatalf("resource failure returned source certainty: %+v", result)
		}
	}
	limits := defaultParseLimits()
	limits.maxMetadataItems = 1
	budget, stop := newParseBudget(context.Background(), limits)
	defer stop()
	func() {
		defer requireBudgetAbort(t, "metadata")
		sourceWrappers(query, searchTokens(query, budget), budget)
	}()
}

func TestWrapperSourceTokenRoles(t *testing.T) {
	for _, query := range []string{`obj.toscalar(SourceA | count)`, `obj.materialize(SourceA)`, `Logs | where X=="materialize(SourceA)"`, `['toscalar'](SourceA)`} {
		budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
		wrappers := sourceWrappers(query, searchTokens(query, budget), budget)
		cancel()
		if len(wrappers) != 0 {
			t.Fatalf("nonbuiltin role %q: %+v", query, wrappers)
		}
	}
}
