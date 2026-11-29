package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Microsoft explicitly permits bracket-escaped let names:
// https://learn.microsoft.com/en-us/kusto/query/let-statement
func TestQuotedLetDeclarationPublicModels(t *testing.T) {
	for _, tc := range []struct{ source, name string }{
		{`['some number']`, "some number"}, {`["some number"]`, "some number"},
		{`['some' ' number']`, "some number"},
		{`['a]b']`, "a]b"}, {`['a\'b']`, "a'b"}, {`[@'a''b']`, "a'b"},
		{`['名.字- key']`, "名.字- key"}, {`['where']`, "where"},
	} {
		query := `let ` + tc.source + `=5; T | where Value > ` + tc.source
		for name, model := range map[string]any{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query), "analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query)} {
			encoded, err := json.Marshal(model)
			if err != nil {
				t.Fatal(err)
			}
			var view struct {
				Errors        []string
				Conditions    []Condition
				LetStatements []LetStatement `json:"let_statements"`
				DataSources   []string       `json:"data_sources"`
				Expression    *ConditionExpression
				Dataflow      *QueryDataflow
			}
			if err = json.Unmarshal(encoded, &view); err != nil {
				t.Fatal(err)
			}
			if len(view.Errors) > 0 || len(view.LetStatements) != 1 || view.LetStatements[0].Name != tc.name || view.LetStatements[0].Expression != "5" {
				t.Fatalf("%s %s declarations: %s", name, query, encoded)
			}
			if len(view.Conditions) != 0 || len(scalarLeaves(view.Expression)) != 1 || scalarLeaves(view.Expression)[0].Text != `Value > `+tc.source {
				t.Fatalf("%s quoted let became a field: %s", name, encoded)
			}
			for _, source := range view.DataSources {
				if source == "let" || source == tc.name {
					t.Fatalf("fabricated source: %s", encoded)
				}
			}
			if view.Dataflow == nil || len(view.Dataflow.Stages) != 1 || view.Dataflow.Stages[0].Source != `where Value > `+tc.source {
				t.Fatalf("source changed: %s", encoded)
			}
			again, _ := json.Marshal(view)
			var copy struct {
				Errors        []string
				Conditions    []Condition
				LetStatements []LetStatement `json:"let_statements"`
				DataSources   []string       `json:"data_sources"`
				Expression    *ConditionExpression
				Dataflow      *QueryDataflow
			}
			if err = json.Unmarshal(again, &copy); err != nil || !reflect.DeepEqual(view, copy) {
				t.Fatal("JSON changed", err)
			}
		}
	}
}

func TestQuotedLetShadowingAndSourceControls(t *testing.T) {
	for _, query := range []string{
		`let ['n']=42; let n=24; T | where Value==n`,
		`let n=42; let ['n']=24; T | where Value==n`,
		`let ['n']=42; T | extend ['n']=24 | where Value==n`,
		`let ['some number']=5; datatable(Value:long)[6] | where Value > ['some number']`,
		`let ['n']=42; let f=(x:long) { let ['n']=24; x > ['n'] }; T | where Value==n`,
		`let ['n']=rand(); T | where Value==['n']`,
	} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.LetStatements) == 0 || len(scalarLeaves(r.Expression)) == 0 {
			t.Fatalf("unsafe quoted binding %s: %+v", query, r)
		}
	}
	r := ExtractConditions(`let ['N']=1; let ['n']=2; T | where Value==N or Value==n`)
	if len(r.Errors) > 0 || len(r.LetStatements) != 2 || r.LetStatements[0].Name != "N" || r.LetStatements[1].Name != "n" || len(r.Conditions) != 1 || !reflect.DeepEqual(r.Conditions[0].Alternatives, []string{"1", "2"}) {
		t.Fatalf("case identities changed: %+v", r)
	}
	for _, query := range []string{`let ['Rows']=SourceA; ['Rows'] | where X==1`, `let ['Rows']=SourceA; T | join (['Rows'] | where X==1) on Id`, `let ['Rows']=SourceA; union ['Rows'],SourceB | where X==1`} {
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.LetStatements) != 1 || r.LetStatements[0].Name != "Rows" {
			t.Fatalf("tabular let %s: %+v", query, r)
		}
		found := false
		for _, source := range r.DataSources {
			if source == "SourceA" {
				found = true
			}
			if source == "Rows" || source == "let" {
				t.Fatalf("local name became source: %+v", r)
			}
		}
		if !found {
			t.Fatalf("declared source lost: %+v", r)
		}
	}
}

func TestLetHeaderLexicalTrivia(t *testing.T) {
	for _, header := range []string{"let\tn", "let\nn", "let /* header ; */ n", "let // header ;\nn", "let ['n']"} {
		query := header + `=5; T | where Value==n`
		r := ExtractConditions(query)
		if len(r.Errors) > 0 || len(r.LetStatements) != 1 || r.LetStatements[0].Name != "n" || len(r.Conditions) != 1 || r.Conditions[0].RHS == nil || r.Conditions[0].RHS.Kind != OperandNumber || r.Conditions[0].RHS.Binding != "n" || r.Conditions[0].Value != "5" {
			t.Fatalf("%q: %+v", query, r)
		}
		if !strings.Contains(r.Dataflow.Stages[0].Source, "Value==n") {
			t.Fatal("source replaced")
		}
	}
}

func TestQuotedLetMalformedAndSharedBudgets(t *testing.T) {
	for _, query := range []string{`let ['n' + 'm']=5; T | where Value==['n']`, `let ['n']=; T | where Value==['n']`} {
		for name, errs := range map[string][]string{"extract": ExtractConditions(query).Errors, "context": ExtractConditionsContext(context.Background(), query).Errors, "analyze": AnalyzeQuery(query).Errors, "analyze context": AnalyzeQueryContext(context.Background(), query).Errors} {
			if len(errs) == 0 {
				t.Fatalf("%s accepted unsupported identity: %s", name, query)
			}
		}
	}
	limits := defaultParseLimits()
	limits.maxWork = 0
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	func() { defer requireBudgetAbort(t, "work budget"); parseLetAssignment(`let ['n']=5`, budget) }()
	limits = defaultParseLimits()
	limits.maxWork = 16
	metadata, cancelMetadata := newParseBudget(context.Background(), limits)
	defer cancelMetadata()
	func() {
		defer requireBudgetAbort(t, "work budget")
		parseLetAssignment(`let ['some' ' number']=5`, metadata)
	}()
	ctx, cancelContext := context.WithCancel(context.Background())
	cancelContext()
	for _, errs := range [][]string{ExtractConditionsContext(ctx, `let ['n']=5; T | where Value==['n']`).Errors, AnalyzeQueryContext(ctx, `let ['n']=5; T | where Value==['n']`).Errors} {
		if len(errs) == 0 || !strings.Contains(errs[0], "context canceled") {
			t.Fatal(errs)
		}
	}
}

func TestQuotedLetDoesNotHideQualifiedPhysicalSources(t *testing.T) {
	for _, source := range []string{`database("db").Alias`, `cluster("c").database("db").Alias`, `workspace("w").Alias`, `app("a").Alias`, `table("Alias")`, `database("db").['Alias']`, `cluster("c").database("db").["Alias"]`} {
		query := `let ['Alias']=SourceA; ` + source + ` | where X==1`
		for _, r := range []*ParseResult{ExtractConditions(query), ExtractConditionsContext(context.Background(), query)} {
			if len(r.Errors) > 0 {
				t.Fatal(r.Errors)
			}
			found := false
			for _, name := range r.DataSources {
				if name == "Alias" {
					found = true
				}
				if name == "database" || name == "cluster" || name == "workspace" || name == "app" || name == "let" {
					t.Fatalf("fabricated source %s: %+v", source, r)
				}
			}
			if !found {
				t.Fatalf("physical source hidden %s: %+v", source, r)
			}
		}
	}
}

func TestQuotedLetLexicalScopeSurvivesJoinReparse(t *testing.T) {
	query := `let ['threshold']=5; T | join (U | where Value > ['threshold']) on Id`
	type child struct {
		Conditions []Condition
		Expression *ConditionExpression
		Errors     []string
	}
	for name, model := range map[string]any{"extract": ExtractConditions(query), "context": ExtractConditionsContext(context.Background(), query), "analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query)} {
		encoded, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors []string
			Joins  []struct {
				Subsearch *child
				Subquery  *child
			}
		}
		if err = json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) > 0 || len(view.Joins) != 1 {
			t.Fatalf("%s: %s", name, encoded)
		}
		c := view.Joins[0].Subsearch
		if c == nil {
			c = view.Joins[0].Subquery
		}
		if c == nil || len(c.Errors) > 0 || len(c.Conditions) != 0 || len(scalarLeaves(c.Expression)) != 1 || scalarLeaves(c.Expression)[0].Text != `Value > ['threshold']` {
			t.Fatalf("%s lost lexical binding: %s", name, encoded)
		}
	}
}

func TestQuotedLetInheritedSourceAndNestedScope(t *testing.T) {
	query := `let ['Rows']=SourceA; let ['threshold']=5; Logs | join (['Rows'] | join (U | where Value > ['threshold']) on Id) on Id`
	r := ExtractConditions(query)
	if len(r.Errors) > 0 || len(r.Joins) != 1 || r.Joins[0].Subsearch == nil {
		t.Fatalf("%+v", r)
	}
	child := r.Joins[0].Subsearch
	if len(child.LetStatements) != 0 {
		t.Fatal("fabricated inherited declaration")
	}
	for _, name := range child.DataSources {
		if name == "Rows" {
			t.Fatal("local binding fabricated as physical source")
		}
	}
	if len(child.Joins) != 1 || child.Joins[0].Subsearch == nil {
		t.Fatalf("%+v", child)
	}
	nested := child.Joins[0].Subsearch
	if len(nested.Conditions) != 0 || len(scalarLeaves(nested.Expression)) != 1 {
		t.Fatalf("lost transitive lexical binding: %+v", nested)
	}
	shadow := ExtractConditions(`let ['threshold']=5; T | join (U | extend ['threshold']=Other | where Value > ['threshold']) on Id`)
	if len(shadow.Errors) > 0 || len(shadow.Joins) != 1 || len(shadow.Joins[0].Subsearch.Conditions) != 0 {
		t.Fatalf("%+v", shadow)
	}
}

func TestQuotedLetInheritedInventorySharesBudget(t *testing.T) {
	limits := defaultParseLimits()
	limits.maxMetadataBytes = 4096
	budget, cancel := newParseBudget(context.Background(), limits)
	defer cancel()
	defer requireBudgetAbort(t, "metadata bytes")
	extractConditionsSource(kqlExtractionSource{Authored: `T | where Value==1`, LexicalLets: map[string]bool{strings.Repeat("n", 8192): true}}, budget)
}
