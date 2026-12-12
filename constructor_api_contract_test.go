package kql

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestConstructorSDKSupportedShapes(t *testing.T) {
	raw, err := os.ReadFile("testdata/kusto_constructor_contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name             string   `json:"name"`
			Query            string   `json:"query"`
			Diagnostics      []string `json:"diagnostics"`
			EvidenceBoundary bool     `json:"evidence_boundary"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, tc := range fixture.Cases {
		if tc.EvidenceBoundary || len(tc.Diagnostics) != 0 {
			continue
		}
		checked++
		t.Run(tc.Name, func(t *testing.T) {
			for _, result := range []any{ExtractConditions(tc.Query), AnalyzeQuery(tc.Query)} {
				r := legacyParseResult(t, result)
				if len(r.Errors) != 0 || len(r.DataSources) != 0 || r.Dataflow == nil || !r.Dataflow.Complete {
					t.Fatalf("supported SDK source shape lost lineage: %+v", r)
				}
			}
		})
	}
	if checked != 13 {
		t.Fatalf("expected thirteen supported SDK controls, got %d", checked)
	}
}

func TestConstructorClosedSchemaAcrossAPIs(t *testing.T) {
	for _, tc := range []struct {
		source, command, field, value string
		names, types, expressions     []string
	}{
		{`datatable(EventID:long, label:string)[4688,"one",1,"two"]`, "datatable", "EventID", "4688", []string{"EventID", "label"}, []string{"long", "string"}, nil},
		{`datatable(EventID:long)[]`, "datatable", "EventID", "4688", []string{"EventID"}, []string{"long"}, nil},
		{`datatable(EventID:long)[4688,]`, "datatable", "EventID", "4688", []string{"EventID"}, []string{"long"}, nil},
		{`datatable(['é space']:string, ['点.名']:long)['a',1]`, "datatable", "点.名", "1", []string{"é space", "点.名"}, []string{"string", "long"}, nil},
		{`print EventID=4688, label="one"`, "print", "EventID", "4688", []string{"EventID", "label"}, []string{"", ""}, []string{"4688", `"one"`}},
		{`print ['é space']='a', ['点.名']=2`, "print", "点.名", "2", []string{"é space", "点.名"}, []string{"", ""}, []string{"'a'", "2"}},
		{`range EventID from 4688 to 4690 step 1`, "range", "EventID", "4688", []string{"EventID"}, []string{""}, nil},
	} {
		query := tc.source + " | where ['" + tc.field + "']==" + tc.value
		for i, value := range allQueryAPIs(query) {
			t.Run(tc.command+"/"+tc.source+"/"+string(rune('0'+i)), func(t *testing.T) {
				assert := func(result any) {
					r := legacyParseResult(t, result)
					if len(r.Errors) != 0 || len(r.DataSources) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Dataflow.Diagnostics) != 0 || len(r.Conditions) != 1 {
						t.Fatalf("constructor contract: %+v", r)
					}
					flow := r.Dataflow
					if len(flow.Stages) != 2 || len(flow.Bindings) != len(tc.names) || len(flow.Scopes) != 2 {
						t.Fatalf("source/filter graph: %+v", flow)
					}
					source, output := flow.Stages[0], flow.Scopes[0]
					if source.Command != tc.command || source.Source != tc.source || source.Effect != "generate" || source.PipeStage != -1 || len(source.Inputs) != 0 || output.Mode != "closed" || output.ParentID != "" || output.Target != nil || source.OutputScopeID != output.ID || !reflect.DeepEqual(source.BindingIDs, output.BindingIDs) {
						t.Fatalf("constructor owner: %+v / %+v", source, output)
					}
					for j, binding := range flow.Bindings {
						if binding.Field != tc.names[j] || binding.DeclaredType != tc.types[j] || binding.Kind != "generated" || binding.InputScopeID != "" || binding.StageID != source.ID || binding.Ordinal != j || source.BindingIDs[j] != binding.ID {
							t.Fatalf("ordered generated binding %d: %+v", j, binding)
						}
						if tc.command != "print" && binding.Expression != "" {
							t.Fatalf("invented per-column row expression: %+v", binding)
						}
						if tc.command == "print" && binding.Expression != tc.expressions[j] {
							t.Fatalf("print RHS lost authored scalar expression: %+v", binding)
						}
					}
					c := r.Conditions[0]
					if c.Field != tc.field || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Value != tc.value || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" || !c.IsComputed || GetEventTypeFromConditions(r) != "" {
						t.Fatalf("generated predicate provenance: %+v", c)
					}
					found := false
					for _, binding := range flow.Bindings {
						found = found || binding.Field == tc.field && binding.ID == c.FieldBinding.BindingID
					}
					if !found {
						t.Fatal("predicate does not resolve to its authored source binding")
					}
				}
				assert(value)
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				switch value.(type) {
				case *ParseResult:
					var decoded ParseResult
					if err = json.Unmarshal(raw, &decoded); err != nil {
						t.Fatal(err)
					}
					assert(&decoded)
				case *SemanticQuery:
					var decoded SemanticQuery
					if err = json.Unmarshal(raw, &decoded); err != nil {
						t.Fatal(err)
					}
					assert(&decoded)
				}
			})
		}
	}
}

func TestConstructorActualPreservesCarriedColumns(t *testing.T) {
	for _, project := range []bool{false, true} {
		body := "X"
		if project {
			body += " | project v"
		}
		query := `let F=(X:(v:long)){` + body + `}; F(datatable(v:long, extra:string)[1,"a"]) | where extra=="a"`
		for _, value := range allQueryAPIs(query) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.Dataflow == nil || len(r.Conditions) != 1 {
				t.Fatalf("constructor actual: %+v", r)
			}
			actual := r.BindingGraph.Invocations[0].Arguments[0].Query
			if actual == nil || actual.Dataflow == nil || !actual.Dataflow.Complete || len(actual.Dataflow.Bindings) != 2 || actual.Dataflow.Bindings[1].Field != "extra" || actual.Dataflow.Bindings[1].Kind != "generated" {
				t.Fatalf("actual source lost its own closed schema: %+v", actual)
			}
			ref := r.Conditions[0].FieldBinding
			if ref == nil {
				t.Fatal("missing downstream binding")
			}
			if project {
				if r.Dataflow.Complete || ref.Kind != "absent" || ref.BindingID != "" {
					t.Fatalf("project restored a removed actual column: %+v", ref)
				}
			} else if !r.Dataflow.Complete || !r.BindingGraph.Complete || ref.Kind != "binding" || ref.BindingID != actual.Dataflow.Bindings[1].ID || ref.BindingQueryPath != invocationActualPath || r.Conditions[0].SourceField != "" {
				t.Fatalf("identity lost carried generated binding: %+v", r)
			}
		}
	}
}
