package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Microsoft union Tables denotes a set of names for K*, never the exact table K.
// https://learn.microsoft.com/en-us/kusto/query/union-operator
func TestUnionWildcardSourceInventoryPublic(t *testing.T) {
	for _, tc := range []struct {
		query             string
		sources, patterns []string
	}{
		{`union K*`, nil, []string{"K*"}},
		{`union database("D") . K*`, nil, []string{`database("D") . K*`}},
		{`union cluster("C") . database("D").K*`, nil, []string{`cluster("C") . database("D").K*`}},
		{`union cluster("C"). database("D").K*`, nil, []string{`cluster("C"). database("D").K*`}},
		{`union cluster("C") /*x*/ . database("D") /*y*/ . K*`, nil, []string{`cluster("C") /*x*/ . database("D") /*y*/ . K*`}},

		{"union\tK*", nil, []string{"K*"}},
		{"union\nK*", nil, []string{"K*"}},
		{`Logs | union K*,Other | search "x"`, []string{"Logs", "Other"}, []string{"K*"}},
		{`union K* | search "x"`, nil, []string{"K*"}},
		{`union table('K*'),Other`, []string{"K*", "Other"}, nil},

		{`union K*,Other`, []string{"Other"}, []string{"K*"}},
		{`union K*,K`, []string{"K"}, []string{"K*"}},
		{`union K*,['K*'],K`, []string{"K*", "K"}, []string{"K*"}},
		{`union K*,database('db').K`, []string{"K"}, []string{"K*"}},
		{`union K*,database('db').['K*']`, []string{"K*"}, []string{"K*"}},

		{`union K*,k`, []string{"k"}, []string{"K*"}},
		{`union *,Other`, []string{"Other"}, []string{"*"}},
		{`union withsource=Origin kind=outer isfuzzy=true K*,Other | where Marker==1`, []string{"Other"}, []string{"K*"}},
		{`Logs | union (database('db').K*),Other | where Marker==1`, []string{"Logs", "Other"}, []string{"database('db').K*"}},
		{`union cluster('c').database('db').K*,Other`, []string{"Other"}, []string{"cluster('c').database('db').K*"}},
		{`union ['K*'],Other`, []string{"K*", "Other"}, nil},
		{`union database('D*').K,Other`, []string{"Other"}, []string{"database('D*').K"}},
		{`union cluster('c').database('D*').K,Other`, []string{"Other"}, []string{"cluster('c').database('D*').K"}},
		{`union database('D*').K,K`, []string{"K"}, []string{"database('D*').K"}},
		{`union database('D*').K,k`, []string{"k"}, []string{"database('D*').K"}},
		{`union hint.concurrency=2 hint.spread=1 K*,Other`, []string{"Other"}, []string{"K*"}},
		{`union (union A*,B*), C*`, nil, []string{"A*", "B*", "C*"}},
		{`union (union A*,B*), A`, []string{"A"}, []string{"A*", "B*"}},
		{`union (A* | union B*,C*), D*`, nil, []string{"A*", "B*", "C*", "D*"}},
		{`union (union database('D*').K*, ['literal*']), C*`, []string{"literal*"}, []string{`database('D*').K*`, "C*"}},
		{`union (union ['Å A*'], database("D É").K*), C*`, []string{"Å A*"}, []string{`database("D É").K*`, "C*"}},
		{`union (A | join (union B*,C*) on Key),D*`, []string{"A"}, []string{"B*", "C*", "D*"}},
		{`union *_CL,Other`, []string{"Other"}, []string{"*_CL"}},
		{`union K*,K*,Other`, []string{"Other"}, []string{"K*"}},
		{`let Local=Other; union K*,Local`, []string{"Other"}, []string{"K*"}},
		{`union K*,Other | where Value=="Bogus*"`, []string{"Other"}, []string{"K*"}},
		{`union K*,Other // union Bogus*
 | where Marker==1`, []string{"Other"}, []string{"K*"}},
	} {
		for _, result := range []any{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query), AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var restored struct {
				Sources  []string `json:"data_sources"`
				Patterns []string `json:"data_source_patterns"`
				Errors   []string `json:"errors"`
			}
			if err = json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if len(restored.Errors) > 0 {
				t.Errorf("%s: %v", tc.query, restored.Errors)
				continue
			}
			if !reflect.DeepEqual(restored.Sources, tc.sources) || !reflect.DeepEqual(restored.Patterns, tc.patterns) {
				t.Errorf("%s: sources=%q patterns=%q want %q / %q", tc.query, restored.Sources, restored.Patterns, tc.sources, tc.patterns)
			}
		}
	}
}

func TestUnionWildcardNestedCommentSpanOwnership(t *testing.T) {
	query := `union ( /*nested*/ union A*, B* /*leg*/ ), C*`
	budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
	defer cancel()
	scan := authoredDataSourcePatterns(query, budget)
	if !reflect.DeepEqual(scan.patterns, []string{"A*", "B*", "C*"}) {
		t.Fatalf("patterns %q", scan.patterns)
	}
	for _, span := range scan.spans {
		if !scan.patternSpans[span] || query[span.Start:span.End] == "" {
			t.Fatalf("unowned pattern span %+v", span)
		}
	}
}

func TestUnionWildcardNestedSourceAndOwnership(t *testing.T) {
	q := `Logs | join (union K*,Other | where Marker==1) on Id`
	r := ExtractConditions(q)
	if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
		t.Fatalf("%+v", r)
	}
	child := r.Joins[0].Subsearch
	if !reflect.DeepEqual(child.DataSources, []string{"Other"}) || !reflect.DeepEqual(child.DataSourcePatterns, []string{"K*"}) {
		t.Fatalf("child %+v", child)
	}
	sem := semanticFromExtraction(r, nil)
	if !reflect.DeepEqual(sem.DataSourcePatterns, r.DataSourcePatterns) || !reflect.DeepEqual(sem.Joins[0].Subquery.DataSourcePatterns, child.DataSourcePatterns) {
		t.Fatal("semantic pattern loss")
	}
	sem.DataSourcePatterns[0] = "changed"
	sem.Joins[0].Subquery.DataSourcePatterns[0] = "changed"
	if r.DataSourcePatterns[0] != "K*" || child.DataSourcePatterns[0] != "K*" {
		t.Fatal("shared pattern storage")
	}
	if r.Dataflow == nil || r.Dataflow.Stages[0].Source != strings.TrimPrefix(q, "Logs | ") {
		t.Fatal("authored join source changed")
	}
}

func TestNestedUnionWildcardInventoryKeepsOpaqueOutput(t *testing.T) {
	result := AnalyzeQuery(`union (union A*,B*), C*`)
	if len(result.Errors) > 0 || result.Dataflow == nil || result.Dataflow.Complete {
		t.Fatalf("expected a valid but opaque union result: %+v", result)
	}
	if !reflect.DeepEqual(result.DataSourcePatterns, []string{"A*", "B*", "C*"}) || len(result.DataSources) != 0 {
		t.Fatalf("inventory sources=%q patterns=%q", result.DataSources, result.DataSourcePatterns)
	}
	foundOpaqueWarning := false
	for _, warning := range result.Warnings {
		if strings.Contains(warning, "unsupported_stage_dataflow") && strings.Contains(warning, "unrepresented union output") {
			foundOpaqueWarning = true
		}
	}
	if !foundOpaqueWarning {
		t.Fatalf("missing opaque union warning: %v", result.Warnings)
	}
}

func TestUnionWildcardInventoryBudgets(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, result := range []*ParseResult{
		ExtractConditionsContext(ctx, `union K*,Other`),
		ExtractConditionsContext(ctx, `union (union A*,B*),C*`),
		extractConditionsContext(context.Background(), `union K*,Other`, parseLimits{maxInputBytes: 128 << 10, maxNestingDepth: 16, maxTokens: 4096, maxWork: 1, maxOutputItems: 4096, maxMetadataItems: 4096, maxMetadataBytes: 1 << 20}),
		extractConditionsContext(context.Background(), `union (union A*,B*),C*`, parseLimits{maxInputBytes: 128 << 10, maxNestingDepth: 16, maxTokens: 4096, maxWork: 1, maxOutputItems: 4096, maxMetadataItems: 4096, maxMetadataBytes: 1 << 20}),
	} {
		if len(result.Errors) == 0 || len(result.DataSources) > 0 || len(result.DataSourcePatterns) > 0 {
			t.Fatalf("partial inventory after failure: %+v", result)
		}
	}
	for _, kind := range []string{"items", "bytes"} {
		limits := defaultParseLimits()
		if kind == "items" {
			limits.maxMetadataItems = 3
		} else {
			limits.maxMetadataBytes = 1
		}
		budget, cancel := newParseBudget(context.Background(), limits)
		func() {
			defer cancel()
			defer func() {
				if value := recover(); value == nil || !strings.Contains(parseFailure(value).Error(), "metadata") {
					t.Errorf("expected metadata budget rejection, got %v", value)
				}
			}()
			authoredDataSourcePatterns(`union K*,Other`, budget)
		}()
	}
}
