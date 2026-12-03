package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// search produces $table and project-smart output, not an unchanged row schema.
// https://learn.microsoft.com/en-us/kusto/query/search-operator#remarks
// https://learn.microsoft.com/en-us/kusto/query/find-operator#output-schema
func TestSearchOutputDataflowIsOpaque(t *testing.T) {
	for _, query := range []string{
		`T | search "needle" | where ['$table'] == "T"`,
		`search "needle" | filter ['$table'] == "T"`,
		`search kind=case_sensitive in (T,U*) "needle" | where ['$table'] == "T"`,
		`T | search * | where EventID == 4688`,
		`T | search "needle" | where Left == Right`,
		`T | extend x=src | search "needle" | where x == "a"`,
		`T | extend ['$table']="authored" | search ['$table']=="authored" | where ['$table']=="authored"`,
		`T | search "alpha" | search "beta" | filter ['$table']=="T"`,
		`materialize(search "needle") | where ['$table']=="T"`,
		`T | union (U | search "needle") | where A == 1`,
	} {
		t.Run(query, func(t *testing.T) {
			for name, model := range map[string]any{
				"extract": ExtractConditions(query), "extract context": ExtractConditionsContext(context.Background(), query),
				"analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query),
			} {
				t.Run(name, func(t *testing.T) {
					encoded, err := json.Marshal(model)
					if err != nil {
						t.Fatal(err)
					}
					// Both public models expose the same graph/condition fields. Reading only
					// these fields does not reinterpret semantic expression condition indexes.
					var view struct {
						Dataflow   *QueryDataflow
						Conditions []Condition
						Errors     []string
					}
					if err = json.Unmarshal(encoded, &view); err != nil {
						t.Fatal(err)
					}
					if len(view.Errors) > 0 || view.Dataflow == nil || view.Dataflow.Complete {
						t.Fatalf("search output certified complete: %s", encoded)
					}
					searchStages := 0
					for _, stage := range view.Dataflow.Stages {
						if stage.Command != "search" {
							continue
						}
						searchStages++
						if stage.Effect != "opaque" || len(stage.BindingIDs) != 0 || len(stage.Inputs) != 1 {
							t.Fatalf("search stage %+v", stage)
						}
						foundScope := false
						for _, scope := range view.Dataflow.Scopes {
							if scope.ID == stage.OutputScopeID {
								foundScope = true
								if scope.Mode != "opaque" {
									t.Fatalf("output scope %+v", scope)
								}
							}
						}
						if !foundScope {
							t.Fatal("missing output scope")
						}
						diagnosticCount := 0
						for _, d := range view.Dataflow.Diagnostics {
							if d.StageID == stage.ID {
								diagnosticCount++
							}
						}
						if diagnosticCount != 1 {
							t.Fatalf("search diagnostics %d", diagnosticCount)
						}
					}
					if searchStages == 0 {
						t.Fatalf("search ownership lost: %s", encoded)
					}
					for _, c := range view.Conditions {
						if c.IsComputed || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "unknown" {
							t.Fatalf("downstream field treated as known: %+v", c)
						}
						if c.RHS != nil && c.RHS.Kind == OperandField && (c.RHS.FieldBinding == nil || c.RHS.FieldBinding.Kind != "unknown") {
							t.Fatalf("downstream RHS field treated as known: %+v", c.RHS)
						}
					}
					roundtrip, err := json.Marshal(view)
					if err != nil {
						t.Fatal(err)
					}
					var copy struct {
						Dataflow   *QueryDataflow
						Conditions []Condition
						Errors     []string
					}
					if err = json.Unmarshal(roundtrip, &copy); err != nil || !reflect.DeepEqual(view, copy) {
						t.Fatal("graph/conditions JSON changed", err)
					}
				})
			}
		})
	}
}

func TestSearchOutputDataflowInsideToScalarKeepsParentInventory(t *testing.T) {
	for _, test := range []struct {
		name, query string
		sources     []string
	}{
		{"database search", `T | extend x=toscalar((search 'x') | count)`, []string{"T"}},
		{"explicit search selectors", `T | extend x=toscalar((search kind=case_sensitive in (Logs,Other) 'x') | count)`, []string{"T", "Logs", "Other"}},
		{"search selector after newline trivia", "T | extend x=toscalar((search\n in (Logs,Other) 'x') | count)", []string{"T", "Logs", "Other"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if errors := Validate(test.query); len(errors) != 0 {
				t.Fatalf("valid nested search query failed validation: %v", errors)
			}
			result := ExtractConditions(test.query)
			if len(result.Errors) != 0 {
				t.Fatalf("valid nested search query failed extraction: %v", result.Errors)
			}
			if !reflect.DeepEqual(result.DataSources, test.sources) {
				t.Fatalf("source inventory = %q, want %q", result.DataSources, test.sources)
			}
			if result.Dataflow == nil || result.Dataflow.Complete {
				t.Fatalf("nested search output should remain explicitly incomplete: %+v", result.Dataflow)
			}
			foundDiagnostic := false
			for _, diagnostic := range result.Dataflow.Diagnostics {
				if diagnostic.Code == "unsupported_stage_dataflow" && strings.Contains(diagnostic.Message, "search output schema") {
					foundDiagnostic = true
				}
			}
			if !foundDiagnostic {
				t.Fatalf("missing explicit incomplete-search diagnostic: %+v", result.Dataflow.Diagnostics)
			}
			if len(result.Dataflow.Scopes) == 0 || result.Dataflow.OutputScopeID == "" {
				t.Fatalf("nested search output scope was lost: %+v", result.Dataflow)
			}
		})
	}
}

func TestSearchReadScopeAndLaterBindings(t *testing.T) {
	query := `T | extend ['$table']="authored", x=src | where x=="before" | search kind=case_sensitive ['$table']=="authored" or x:"needle" | filter x=="after" | extend Fresh=1 | where Fresh==1`
	r := ExtractConditions(query)
	if len(r.Errors) > 0 || r.Dataflow == nil {
		t.Fatalf("%+v", r)
	}
	leaves := searchLeaves(r.Expression)
	if len(leaves) != 1 {
		t.Fatalf("searches %+v", leaves)
	}
	search := leaves[0]
	stage := r.Dataflow.Stages[2]
	if search.Text != `['$table']=="authored" or x:"needle"` || search.Kind != "case_sensitive" || search.Scope != "input" || search.StageID != stage.ID || search.InputScopeID != stage.Inputs[0].ScopeID || search.InputScopeID != r.Dataflow.Stages[1].OutputScopeID {
		t.Fatalf("search read scope/source changed: %+v", search)
	}
	if len(r.Conditions) != 3 || r.Conditions[0].FieldBinding.Kind != "binding" || r.Conditions[1].FieldBinding.Kind != "unknown" || r.Conditions[2].FieldBinding.Kind != "binding" {
		t.Fatalf("before/after bindings: %+v", r.Conditions)
	}
	fresh := r.Dataflow.Bindings[len(r.Dataflow.Bindings)-1]
	if fresh.Field != "Fresh" || fresh.InputScopeID != r.Dataflow.Stages[3].OutputScopeID {
		t.Fatalf("post-search assignment %+v", fresh)
	}
	semantic := semanticFromExtraction(r, nil)
	if !reflect.DeepEqual(r.Dataflow, semantic.Dataflow) {
		t.Fatal("semantic graph changed")
	}
	semantic.Dataflow.Diagnostics[0].Message = "mutated"
	semantic.Dataflow.Scopes[3].Mode = "mutated"
	semantic.Expression.Children[1].Search.Text = "mutated"
	if r.Dataflow.Diagnostics[0].Message == "mutated" || r.Dataflow.Scopes[3].Mode == "mutated" || search.Text == "mutated" {
		t.Fatal("semantic metadata aliases extraction")
	}
}

func TestSearchChildOutputRemainsLocal(t *testing.T) {
	q := `T | join (U | search "needle" | where ['$table']=="U") on Id`
	type childView struct {
		Dataflow   *QueryDataflow
		Conditions []Condition
		Errors     []string
	}
	for name, model := range map[string]any{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q), "analyze": AnalyzeQuery(q), "analyze context": AnalyzeQueryContext(context.Background(), q)} {
		encoded, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors []string
			Joins  []struct {
				Subsearch *childView
				Subquery  *childView
			}
		}
		if err = json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) > 0 || len(view.Joins) != 1 {
			t.Fatalf("%s: %s", name, encoded)
		}
		child := view.Joins[0].Subsearch
		if child == nil {
			child = view.Joins[0].Subquery
		}
		if child == nil || len(child.Errors) > 0 || child.Dataflow == nil || child.Dataflow.Complete || len(child.Conditions) != 1 || child.Conditions[0].FieldBinding == nil || child.Conditions[0].FieldBinding.Kind != "unknown" {
			t.Fatalf("%s child search output known: %s", name, encoded)
		}
	}
}

func TestSearchLaterAssignmentPublicModels(t *testing.T) {
	q := `T | search "needle" | extend ['$table']="explicit" | filter ['$table']=="explicit"`
	for name, model := range map[string]any{"extract": ExtractConditions(q), "context": ExtractConditionsContext(context.Background(), q), "analyze": AnalyzeQuery(q), "analyze context": AnalyzeQueryContext(context.Background(), q)} {
		encoded, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Dataflow   *QueryDataflow
			Conditions []Condition
			Errors     []string
		}
		if err = json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) > 0 || view.Dataflow == nil || view.Dataflow.Complete || len(view.Conditions) != 1 || view.Conditions[0].FieldBinding == nil || view.Conditions[0].FieldBinding.Kind != "binding" || len(view.Dataflow.Bindings) != 1 {
			t.Fatalf("%s: %s", name, encoded)
		}
		binding := view.Dataflow.Bindings[0]
		if binding.Field != "$table" || binding.Expression != `"explicit"` || binding.InputScopeID != view.Dataflow.Stages[0].OutputScopeID || binding.ID != view.Conditions[0].FieldBinding.BindingID {
			t.Fatalf("new assignment lost: %+v", binding)
		}
	}
}

func TestSearchPreventsInputEventProofIncludingLegacyGraphs(t *testing.T) {
	for _, q := range []string{
		`SecurityEvent | search "needle" | where EventID==4688`,
		`SecurityEvent | where EventID==4688 | search "needle"`,
		`search in (SecurityEvent,Other) "needle" | filter EventID==4688`,
	} {
		r := ExtractConditions(q)
		if len(r.Errors) > 0 {
			t.Fatal(r.Errors)
		}
		if got := GetEventTypeFromConditions(r); got != "" {
			t.Fatalf("%s: %s", q, got)
		}
		// Persisted pre-fix graphs described search as a preserving filter. They
		// must fail closed even if their complete/inherit annotations look valid.
		r.Dataflow.Complete = true
		r.Dataflow.Diagnostics = nil
		r.Warnings = nil
		for i := range r.Dataflow.Stages {
			s := &r.Dataflow.Stages[i]
			if s.Command == "search" {
				s.Effect = "filter"
				for j := range r.Dataflow.Scopes {
					if r.Dataflow.Scopes[j].ID == s.OutputScopeID {
						r.Dataflow.Scopes[j].Mode = "inherit"
					}
				}
			}
		}
		for i := range r.Conditions {
			r.Conditions[i].FieldBinding.Kind = "input"
		}
		budget := &eventProofBudget{items: eventProofMaxItems, bytes: eventProofMaxBytes}
		if _, accepted := eventFilterChain(r, budget); accepted {
			t.Fatal("legacy search chain accepted")
		}
		for _, roundtrip := range []bool{false, true} {
			p := r
			if roundtrip {
				b, _ := json.Marshal(r)
				p = &ParseResult{}
				if err := json.Unmarshal(b, p); err != nil {
					t.Fatal(err)
				}
			}
			if got := GetEventTypeFromConditions(p); got != "" {
				t.Fatalf("legacy search graph inferred %s", got)
			}
		}
	}
	for _, command := range []string{"where", "filter"} {
		if got := GetEventTypeFromConditions(ExtractConditions(`SecurityEvent | ` + command + ` EventID==4688 | ` + command + ` User=="a"`)); got != "windows_4688" {
			t.Fatalf("%s regression: %s", command, got)
		}
	}
}

func TestSearchLeafCannotBorrowWhereStageForEventProof(t *testing.T) {
	r := ExtractConditions(`SecurityEvent | where EventID==4688 | where true`)
	if len(r.Errors) > 0 || r.Expression == nil || len(r.Expression.Children) != 2 || r.Expression.Children[1].Scalar == nil {
		t.Fatalf("unexpected control: %+v", r)
	}
	if got := GetEventTypeFromConditions(r); got != "windows_4688" {
		t.Fatalf("where control %s", got)
	}
	scalar := r.Expression.Children[1].Scalar
	r.Expression.Children[1] = &ConditionExpression{Operator: BooleanSearch, Search: &SearchPredicate{Text: `"needle"`, Scope: "input", StageID: scalar.StageID, InputScopeID: scalar.InputScopeID, PipeStage: scalar.PipeStage, Pipeline: scalar.Pipeline}}
	// Caller graphs can attach a search leaf to an otherwise valid-looking WHERE
	// chain. The leaf itself must reject proof, not merely the stage command.
	for _, roundtrip := range []bool{false, true} {
		p := r
		if roundtrip {
			b, _ := json.Marshal(r)
			p = &ParseResult{}
			if err := json.Unmarshal(b, p); err != nil {
				t.Fatal(err)
			}
		}
		if got := GetEventTypeFromConditions(p); got != "" {
			t.Fatalf("search leaf proved %s", got)
		}
	}
}
