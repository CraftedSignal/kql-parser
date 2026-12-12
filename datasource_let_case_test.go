package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// Tables and let identifiers are case-sensitive; database names are the
// documented exception: https://learn.microsoft.com/en-us/kusto/query/schema-entities/entity-names
func TestDataSourcesLetIdentityUsesExactCase(t *testing.T) {
	cases := []struct {
		query string
		want  []string
	}{
		{`let Local=SourceA; local | where X==1`, []string{"SourceA", "local"}},
		{`let Local=SourceA; Local | where X==1`, []string{"SourceA"}},
		{`let local=SourceA; Local | where X==1`, []string{"SourceA", "Local"}},
		{`let local=SourceA; local | where X==1`, []string{"SourceA"}},
		{`let Local=SourceA; let local=SourceB; union Local,local,LOCAL | where X==1`, []string{"SourceA", "SourceB", "LOCAL"}},
		{`let Local=SourceA; database("db").local | where X==1`, []string{"SourceA", "local"}},
		{`let Local=SourceA; table("Local") | where X==1`, []string{"SourceA", "Local"}},
		{`let Local=SourceA; local | extend N=strlen(X) | where N>1`, []string{"SourceA", "local"}},
		{`let Local=SourceA; union local,SourceB | where X==1 | project X`, []string{"SourceA", "local", "SourceB"}},
		{`let Local=SourceA; Local | where X=="local" | project X`, []string{"SourceA"}},
		{`let Local=SourceA; union local,Local,SourceA,sourcea | where X==1`, []string{"SourceA", "local", "sourcea"}},
		{`let Local=SourceA; table("where") | where X==1`, []string{"SourceA", "where"}},
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, r := range []*ParseResult{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query)} {
				if len(r.Errors) != 0 {
					t.Fatalf("errors: %v", r.Errors)
				}
				if !reflect.DeepEqual(r.DataSources, tc.want) {
					t.Errorf("sources=%q want=%q", r.DataSources, tc.want)
				}
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(decoded.DataSources, tc.want) {
					t.Errorf("JSON sources=%q want=%q", decoded.DataSources, tc.want)
				}
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				if len(r.Errors) != 0 {
					t.Fatalf("semantic errors: %v", r.Errors)
				}
				if !reflect.DeepEqual(r.DataSources, tc.want) {
					t.Errorf("semantic sources=%q want=%q", r.DataSources, tc.want)
				}
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var decoded SemanticQuery
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(decoded.DataSources, tc.want) {
					t.Errorf("semantic JSON sources=%q want=%q", decoded.DataSources, tc.want)
				}
			}
		})
	}
}

func TestDataSourcesInheritedLetIdentityUsesExactCase(t *testing.T) {
	type fixture struct {
		query  string
		levels [][]string
	}
	var cases []fixture
	for _, declaration := range []string{`let Local=SourceA;`, `let ['Local']=SourceA;`, `let ["Local"]=SourceA;`} {
		for _, variant := range []struct {
			source   string
			physical bool
		}{
			{`local`, true}, {`['local']`, true}, {`Local`, false}, {`['Local']`, false},
			{`['lo\u0063al']`, true}, {`['Lo\u0063al']`, false}, {`['lo' 'cal']`, true}, {`['Lo' 'cal']`, false},
		} {
			source, physical := variant.source, variant.physical
			parent := []string{"SourceA", "Logs"}
			child := []string{"SourceA"}
			if physical {
				parent = append(parent, "local")
				child = []string{"local"}
			}
			cases = append(cases, fixture{declaration + ` Logs | join (` + source + ` | where X==1) on Id`, [][]string{parent, child}})
		}
	}
	cases = append(cases, fixture{`let ['Local.Name']=SourceA; Logs | join (['local.name'] | where X==1) on Id`, [][]string{{"SourceA", "Logs", "local.name"}, {"local.name"}}})
	cases = append(cases, fixture{`let ['Local.Name']=SourceA; Logs | join (['Local.Name'] | where X==1) on Id`, [][]string{{"SourceA", "Logs"}, {"SourceA"}}})
	for _, source := range []string{`database("db").Local`, `database("DB").Local`, `table("Local")`, `database("db").['Local']`} {
		cases = append(cases, fixture{`let ['Local']=SourceA; Logs | join (` + source + ` | where X==1) on Id`, [][]string{{"SourceA", "Logs", "Local"}, {"Local"}}})
	}
	for _, source := range []string{`local`, `Local`} {
		parent := []string{"SourceA", "Logs", "Intermediate"}
		child := []string{"Intermediate"}
		inner := []string{"SourceA"}
		if source == "local" {
			parent = append(parent, "local")
			child = append(child, "local")
			inner = []string{"local"}
		} else {
			child = append(child, "SourceA")
		}
		cases = append(cases, fixture{`let ['Local']=SourceA; Logs | join (Intermediate | join (` + source + ` | where X==1) on Id) on Id`, [][]string{parent, child, inner}})
	}
	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			for _, r := range []*ParseResult{ExtractConditions(tc.query), ExtractConditionsContext(context.Background(), tc.query)} {
				assertDatasourceCaseLevels(t, r, tc.levels)
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var decoded ParseResult
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				assertDatasourceCaseLevels(t, &decoded, tc.levels)
			}
			for _, r := range []*SemanticQuery{AnalyzeQuery(tc.query), AnalyzeQueryContext(context.Background(), tc.query)} {
				assertSemanticDatasourceCaseLevels(t, r, tc.levels)
				data, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				var decoded SemanticQuery
				if err = json.Unmarshal(data, &decoded); err != nil {
					t.Fatal(err)
				}
				assertSemanticDatasourceCaseLevels(t, &decoded, tc.levels)
			}
		})
	}
}

func assertDatasourceCaseLevels(t *testing.T, r *ParseResult, levels [][]string) {
	t.Helper()
	for depth, want := range levels {
		if r == nil || len(r.Errors) > 0 {
			t.Fatalf("level%d parse: %+v", depth, r)
		}
		if !reflect.DeepEqual(r.DataSources, want) {
			t.Errorf("level%d sources=%q want=%q", depth, r.DataSources, want)
		}
		if depth < len(levels)-1 {
			if len(r.Joins) != 1 {
				t.Fatalf("level%d joins=%+v", depth, r.Joins)
			}
			r = r.Joins[0].Subsearch
		}
	}
}
func assertSemanticDatasourceCaseLevels(t *testing.T, r *SemanticQuery, levels [][]string) {
	t.Helper()
	for depth, want := range levels {
		if r == nil || len(r.Errors) > 0 {
			t.Fatalf("level%d semantic parse: %+v", depth, r)
		}
		if !reflect.DeepEqual(r.DataSources, want) {
			t.Errorf("level%d semantic sources=%q want=%q", depth, r.DataSources, want)
		}
		if depth < len(levels)-1 {
			if len(r.Joins) != 1 {
				t.Fatalf("level%d semantic joins=%+v", depth, r.Joins)
			}
			r = r.Joins[0].Subquery
		}
	}
}

func TestDataSourcesQuotedPhysicalIdentities(t *testing.T) {
	for _, tc := range []struct{ source, name string }{
		{`['local']`, "local"}, {`["local"]`, "local"}, {`['lo' 'cal']`, "local"},
		{`['lo\u0063al']`, "local"}, {`['表']`, "表"}, {"['lo' // identifier\n 'cal']", "local"}, {`['Local Name']`, "Local Name"}, {`['Local.Name']`, "Local.Name"},
		{`['where']`, "where"}, {`['union']`, "union"}, {`['1day']`, "1day"}, {`['DummyTable']`, "DummyTable"},
	} {
		for _, q := range []string{tc.source + ` | where X==1`, `let ['Local']=SourceA; ` + tc.source + ` | where X==1`, `Logs | union ` + tc.source + ` | where X==1`} {
			want := []string{tc.name}
			if q[0] == 'l' {
				want = []string{"SourceA", tc.name}
			} else if len(q) > 4 && q[:4] == "Logs" {
				want = []string{"Logs", tc.name}
			}
			t.Run(q, func(t *testing.T) {
				for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
					assertDatasourceCaseLevels(t, r, [][]string{want})
					data, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					var decoded ParseResult
					if err = json.Unmarshal(data, &decoded); err != nil {
						t.Fatal(err)
					}
					assertDatasourceCaseLevels(t, &decoded, [][]string{want})
					if q == tc.source+` | where X==1` && tc.source == `['lo' 'cal']` && (r.Dataflow == nil || len(r.Dataflow.Scopes) == 0 || r.Dataflow.Scopes[0].Source != tc.source) {
						t.Fatalf("quoted compound source replaced: %+v", r.Dataflow)
					}
					if len(q) > 4 && q[:4] == "Logs" && (r.Dataflow == nil || len(r.Dataflow.Stages) == 0 || r.Dataflow.Stages[0].Source != "union "+tc.source) {
						t.Fatalf("authored union source changed: %+v", r.Dataflow)
					}
				}
				for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
					assertSemanticDatasourceCaseLevels(t, r, [][]string{want})
					data, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					var decoded SemanticQuery
					if err = json.Unmarshal(data, &decoded); err != nil {
						t.Fatal(err)
					}
					assertSemanticDatasourceCaseLevels(t, &decoded, [][]string{want})
				}
			})
		}
	}
	for _, q := range []string{`Logs | where X==['Other']`, `Logs | where X=="['Other']"`, `Logs | extend N=['Other'] | where N==1`, `Logs | project ['union'] | where ['union']==1`} {
		assertDatasourceCaseLevels(t, ExtractConditions(q), [][]string{{"Logs"}})
		assertSemanticDatasourceCaseLevels(t, AnalyzeQuery(q), [][]string{{"Logs"}})
	}
	for _, statement := range []string{`['Fn']()`, `['Object'].Field`, `['Object']['Key']`, `['Name']+1`, `['Name' + 'Other']`, `where X==['Other']`, `database("db").['Fn']()`, `database("db").['Object']['Key']`} {
		if got := sourcePositionDataSource(statement, nil, nil); got != "" {
			t.Errorf("non-table %q became source %q", statement, got)
		}
	}
}

func TestDataSourcesQuotedIdentityBudgetsAndDiagnostics(t *testing.T) {
	for _, query := range []string{`['Name' | where X==1`} {
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed quoted source accepted: %+v", r)
			}
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(query), AnalyzeQueryContext(context.Background(), query)} {
			if len(r.Errors) == 0 {
				t.Fatalf("malformed semantic quoted source accepted: %+v", r)
			}
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 0
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	func() { defer requireBudgetAbort(t, "work budget"); leadingDataSource(`['Name']`, nil, budget) }()
	ctx, canceled := context.WithCancel(context.Background())
	canceled()
	if r := ExtractConditionsContext(ctx, `['Name'] | where X==1`); len(r.Errors) == 0 || len(r.DataSources) > 0 {
		t.Fatalf("canceled source extraction: %+v", r)
	}
	if r := AnalyzeQueryContext(ctx, `['Name'] | where X==1`); len(r.Errors) == 0 || len(r.DataSources) > 0 {
		t.Fatalf("canceled source analysis: %+v", r)
	}
}

func TestQuotedSourceNormalizationRoleControls(t *testing.T) {
	for _, q := range []string{`Logs | where obj['lo' 'cal']=="x"`, `Logs | where Dyn==dynamic(["lo","cal"])`, `Logs | project ['lo' 'cal']=X | where ['local']==1`} {
		assertDatasourceCaseLevels(t, ExtractConditions(q), [][]string{{"Logs"}})
		assertSemanticDatasourceCaseLevels(t, AnalyzeQuery(q), [][]string{{"Logs"}})
	}
	q := `['lo' 'cal'] | union _dyn | where X==1`
	for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
		assertDatasourceCaseLevels(t, r, [][]string{{"local", "_dyn"}})
		if r.Dataflow == nil || len(r.Dataflow.Scopes) == 0 || r.Dataflow.Scopes[0].Source != `['lo' 'cal']` {
			t.Fatalf("authored compound source changed: %+v", r.Dataflow)
		}
	}
	assertSemanticDatasourceCaseLevels(t, AnalyzeQuery(q), [][]string{{"local", "_dyn"}})
}

func TestDataSourcesParenthesizedUnionCompatibility(t *testing.T) {
	for _, q := range []string{`union (SourceA),SourceB | where X==1`, `Logs | union (SourceA),SourceB | where X==1`, `union (SourceA | project X),SourceB | where X==1`, `union (SourceA | where X==1),SourceB | where X==1`} {
		want := []string{"SourceA", "SourceB"}
		if q[0] == 'L' {
			want = []string{"Logs", "SourceA", "SourceB"}
		}
		for _, r := range []*ParseResult{ExtractConditions(q), ExtractConditionsContext(context.Background(), q)} {
			assertDatasourceCaseLevels(t, r, [][]string{want})
		}
		for _, r := range []*SemanticQuery{AnalyzeQuery(q), AnalyzeQueryContext(context.Background(), q)} {
			assertSemanticDatasourceCaseLevels(t, r, [][]string{want})
		}
	}
}
