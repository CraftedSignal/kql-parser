package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestAuthoredPipelineSourcePublic(t *testing.T) {
	cases := []struct {
		query   string
		sources []string
	}{
		{`database("D").['A B'] | where X==1`, []string{`database("D").['A B']`}},
		{`database("D").['A' ' B'] | where X==1`, []string{`database("D").['A' ' B']`}},
		{`cluster("C").database("D").['A-B'] | where X==1`, []string{`cluster("C").database("D").['A-B']`}},
		{`workspace("W").['A.B'] | where X==1`, []string{`workspace("W").['A.B']`}},
		{`app("A").['A B'] | where X==1`, []string{`app("A").['A B']`}},
		{`['源 A'] | where X==1`, []string{`['源 A']`}},
		{`Logs | union database("D").['A B'] | where X==1`, []string{"Logs", `database("D").['A B']`}},
		{`Logs | union (database("D").['A B'] | where X==1)`, []string{"Logs", `database("D").['A B']`}},
		{`database("D") /* scope */ . ['A B'] | where X==1`, []string{`database("D") /* scope */ . ['A B']`}},
		{`database("D").['A B'] | union _A_B_ | where X==1`, []string{`database("D").['A B']`, "_A_B_"}},
		{`table("A B") | where X==1`, []string{""}},
		{`extend x=1 | where x==1`, []string{""}},
		{`| where X==1`, []string{""}},
		{`DummyTable | where X==1`, []string{"DummyTable"}},
	}
	cases = append(cases, []struct {
		query   string
		sources []string
	}{
		{`Logs | join (database("D").['A B'] | where X==1) on Id`, []string{"Logs", `database("D").['A B']`}},
		{`let Local=SourceA; Local | where X==1`, []string{"Local"}},
		{`search "needle" | where X==1`, []string{""}},
		{`print X=1 | where X==1`, []string{""}},
		{`range X from 1 to 3 step 1 | where X==1`, []string{""}},
		{`database("D").['A B'] | where len(Field)>1`, []string{`database("D").['A B']`}},
		{`database("D").['A B'] | extend x=bag['a'] | where x==1`, []string{`database("D").['A B']`}},
		{`union database("D").['A B'],['Other Name'] | where X==1`, []string{"", `database("D").['A B']`, `['Other Name']`}},
	}...)
	cases = append(cases, []struct {
		query   string
		sources []string
	}{
		{"// leading\nextend x=1 | where x==1", []string{""}},
		{`['where'] | where X==1`, []string{`['where']`}},
		{`database("D").['A\u0020B'] | where X==1`, []string{`database("D").['A\u0020B']`}},
	}...)
	cases = append(cases, struct {
		query   string
		sources []string
	}{`let ['Local Name']=SourceA; ['Local Name'] | where X==1`, []string{`['Local Name']`}})
	cases = append(cases, []struct {
		query   string
		sources []string
	}{
		{`{SourceTable} | where X==1`, []string{`{SourceTable}`}},
		{`{{SourceTable}} | where X==1`, []string{`{{SourceTable}}`}},
		{`(union A, B)`, []string{"", "A", "B"}},
		{`((A | where x == 1))`, []string{"", "", "A"}},
		{`/* lead */ ((A | where x == "literal ) |") /* tail */)`, []string{"", "", "A"}},
		{`(union (A | where x == 1), B)`, []string{"", "A", "B"}},
		{`(A | join (B | where x == 1) on Id)`, []string{"", "A", "B"}},
		{`union ((union A,B)), C`, []string{"", "", "", "A", "B", "C"}},
		{`union ((union A,B)), ((union C,D))`, []string{"", "", "", "A", "B", "", "", "C", "D"}},
		{`union ( /* outer */ (union A,B) /* inner */ ), C`, []string{"", "", "", "A", "B", "C"}},
		{`union ((union A,B)), C | where X == "((union fake, broken))"`, []string{"", "", "", "A", "B", "C"}},
		{`Logs | join ((B)) on Key`, []string{"Logs", "", "B"}},
		{`Logs | join (union A,B) on Key`, []string{"Logs", "", "A", "B"}},
		{`union ((union A,B)), C | join (D) on Key`, []string{"", "", "", "A", "B", "C", "D"}},
	}...)
	cases = append(cases, []struct {
		query   string
		sources []string
	}{
		{`union K*,Other | where X==1`, []string{"", "K*", "Other"}},
		{`union *K,K* | where X==1`, []string{"", "*K", "K*"}},
		{`union database("D*").K*,K | where X==1`, []string{"", `database("D*").K*`, "K"}},
		{`Logs | join (union K*,K | where X==1) on Id`, []string{"Logs", "", "K*", "K"}},
	}...)
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, result := range []any{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query), AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var model struct {
					Errors    []string
					Pipelines []Pipeline
					Dataflow  *QueryDataflow
				}
				if err = json.Unmarshal(raw, &model); err != nil {
					t.Fatal(err)
				}
				var sources []string
				for _, p := range model.Pipelines {
					sources = append(sources, p.Source)
				}
				if len(model.Errors) > 0 || model.Dataflow == nil || !reflect.DeepEqual(sources, tc.sources) {
					t.Errorf("sources=%q errors=%q; want%q", sources, model.Errors, tc.sources)
					continue
				}
				for _, scope := range model.Dataflow.Scopes {
					if scope.Mode == "input" && scope.Pipeline >= 0 && scope.Pipeline < len(model.Pipelines) && scope.Source != model.Pipelines[scope.Pipeline].Source {
						t.Errorf("scope source %q differs from pipeline %q", scope.Source, model.Pipelines[scope.Pipeline].Source)
					}
				}
			}
		})
	}
}

func TestAuthoredPipelineSourceResources(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	limits := defaultParseLimits()
	limits.maxWork = 1
	for _, query := range []string{`database("D").['A B'] | where X==1`, `((A | where x == 1))`, `union ((union A,B)), ((union C,D))`} {
		for _, result := range []*ParseResult{ExtractConditionsContext(ctx, query), extractConditionsContext(context.Background(), query, limits)} {
			if len(result.Errors) == 0 || result.Dataflow != nil || len(result.Pipelines) > 0 {
				t.Fatalf("resource failure returned source graph for %q: %+v", query, result)
			}
		}
	}
	if got := ExtractConditions(`/* leading */ extend x=1 | where x==1`); len(got.Errors) == 0 {
		t.Fatal("pre-existing unsupported operator prefix lost diagnostics")
	}
	if got := ExtractConditions(`database("D").['A B' | where X==1`); len(got.Errors) == 0 {
		t.Fatal("malformed source lost diagnostics")
	}
	if got := AnalyzeQuery(`union ((union A,B)), ((union C,D)`); len(got.Errors) == 0 {
		t.Fatalf("malformed nested union lost diagnostics: %+v", got)
	}
	extractor := conditionExtractor{}
	if extractor.authoredPipelineSource(nil) != "" {
		t.Fatal("missing source context supplied identity")
	}
}

func TestNestedUnionCommentSourceInventory(t *testing.T) {
	cases := []struct {
		query           string
		sources         []string
		pipelineSources []string
	}{
		{`union ( /* outer union Ghost,Missing */ (union A,B) /* inner union Ghost,Missing */ ), C`, []string{"A", "B", "C"}, []string{"", "", "", "A", "B", "C"}},
		{`union ((union A,B)), C`, []string{"A", "B", "C"}, []string{"", "", "", "A", "B", "C"}},
		{`union ( /* outer union Ghost,Missing */ (union A,B) /* inner union Ghost,Missing */ ), C | where X == "((union Ghost,Missing))"`, []string{"A", "B", "C"}, []string{"", "", "", "A", "B", "C"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, result := range []any{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query), AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var got struct {
					Errors     []string   `json:"errors"`
					DataSource []string   `json:"data_sources"`
					Pipelines  []Pipeline `json:"pipelines"`
				}
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				pipelineSources := make([]string, 0, len(got.Pipelines))
				for _, pipeline := range got.Pipelines {
					pipelineSources = append(pipelineSources, pipeline.Source)
				}
				if len(got.Errors) > 0 || !reflect.DeepEqual(got.DataSource, tc.sources) || !reflect.DeepEqual(pipelineSources, tc.pipelineSources) {
					t.Errorf("data sources=%q pipeline sources=%q errors=%q; want %q, %q", got.DataSource, pipelineSources, got.Errors, tc.sources, tc.pipelineSources)
				}
			}
		})
	}
}

func TestAuthoredPipelineSourceSearchInventory(t *testing.T) {
	cases := []struct {
		query, source string
		inventory     []string
	}{
		{`{SourceTable} | search "x"`, `{SourceTable}`, []string{"SecurityEvent"}},
		{`{{SourceTable}} | search "x"`, `{{SourceTable}}`, []string{"SecurityEvent"}},
		{`database("D") . Logs | search "x"`, `database("D") . Logs`, []string{`database("D").Logs`}},
		{`database("D") /* qualifier */ . Logs | search "x"`, `database("D") /* qualifier */ . Logs`, []string{`database("D").Logs`}},
		{`Logs | search "x"`, "Logs", []string{"Logs"}},
		{`extend X=1 | search "x"`, "", nil},
		{`DummyTable | search "x"`, "DummyTable", []string{"DummyTable"}},
		{`database("D").['A B'] | search "x"`, `database("D").['A B']`, []string{"A B"}},
	}
	for _, tc := range cases {
		for _, result := range []any{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query), AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors      []string
				Pipelines   []Pipeline
				DataSources []string `json:"data_sources"`
				Dataflow    *QueryDataflow
			}
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) > 0 || len(got.Pipelines) != 1 || got.Pipelines[0].Source != tc.source || !reflect.DeepEqual(got.DataSources, tc.inventory) {
				t.Errorf("%s: source=%+v inventory=%q errors=%q; want %q %q", tc.query, got.Pipelines, got.DataSources, got.Errors, tc.source, tc.inventory)
			}
		}
	}
}
