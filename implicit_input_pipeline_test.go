package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Microsoft binder witnesses: branch bodies start with operators, not sources.
// https://learn.microsoft.com/en-us/kusto/query/fork-operator
// https://learn.microsoft.com/en-us/kusto/query/facet-operator
func TestImplicitInputPipelinesNativeAndPublic(t *testing.T) {
	for _, tc := range []struct {
		query      string
		operators  []int
		commands   []string
		incomplete bool
	}{
		{`T | fork (as U | project X) (project X) | union U`, []int{2, 2, 1, 0}, []string{"fork", "as", "project", "project", "union"}, false},
		{`T | facet by X with (as U | project X) | union U`, []int{2, 2, 0}, []string{"facet", "as", "project", "union"}, false},
		{`T | fork (project X | as U) (where X in ((U | project X)))`, []int{1, 2, 1}, []string{"fork", "project", "as", "where"}, true},
		{`T | fork (filter X=="a") (take 5)`, []int{1, 1, 1}, []string{"fork", "filter", "take"}, true},
		{`T | facet by X with (filter X=="a")`, []int{1, 1}, []string{"facet", "filter"}, true},
		{`T | fork (filter X=="a" | project X) (take 5)`, []int{1, 2, 1}, []string{"fork", "filter", "project", "take"}, true},
		{`T | fork (as U) (project X)`, []int{1, 1, 1}, []string{"fork", "as", "project"}, false},
		{`T | facet by X with (project X)`, []int{1, 1}, []string{"facet", "project"}, false},
		{`T | fork (where X == 1 | project X) (take 5)`, []int{1, 2, 1}, []string{"fork", "where", "project", "take"}, true},
		{"T | facet by X with (/* 雪 */ project X | take 5) | where X == 2", []int{2, 2}, []string{"facet", "project", "take", "where"}, false},
	} {
		t.Run(tc.query, func(t *testing.T) {
			if errs := nativeAsErrors(tc.query); len(errs) != 0 {
				t.Fatalf("native grammar: %v", errs)
			}
			var baseline *QueryDataflow
			for name, result := range map[string]any{"extract": ExtractConditions(tc.query), "extract context": ExtractConditionsContext(context.Background(), tc.query), "analyze": AnalyzeQuery(tc.query), "analyze context": AnalyzeQueryContext(context.Background(), tc.query)} {
				encoded, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				var view struct {
					Errors               []string        `json:"errors"`
					Pipelines            []Pipeline      `json:"pipelines"`
					Dataflow             *QueryDataflow  `json:"dataflow"`
					Conditions           []Condition     `json:"conditions"`
					ExpressionIncomplete bool            `json:"expression_incomplete"`
					Expression           json.RawMessage `json:"expression"`
					DataSources          []string        `json:"data_sources"`
				}
				if err := json.Unmarshal(encoded, &view); err != nil {
					t.Fatal(err)
				}
				if len(view.Errors) != 0 || view.Dataflow == nil || view.Dataflow.Complete || view.ExpressionIncomplete != tc.incomplete {
					t.Fatalf("%s: %s", name, encoded)
				}
				if tc.incomplete && len(view.Expression) != 0 && string(view.Expression) != "null" {
					t.Fatalf("%s published complete branch expression", name)
				}
				if !reflect.DeepEqual(view.DataSources, []string{"T"}) {
					t.Fatalf("%s invented a physical alias/operator source: %v", name, view.DataSources)
				}
				if len(view.Pipelines) != len(tc.operators) {
					t.Fatalf("%s pipelines: %+v", name, view.Pipelines)
				}
				for i, want := range tc.operators {
					if view.Pipelines[i].Operators != want {
						t.Fatalf("%s pipeline %d lost operators: %+v", name, i, view.Pipelines[i])
					}
				}
				if len(view.Dataflow.Stages) != len(tc.commands) {
					t.Fatalf("%s stages: %+v", name, view.Dataflow.Stages)
				}
				localOrdinals := map[int]int{}
				for i, stage := range view.Dataflow.Stages {
					if stage.Command != tc.commands[i] || stage.Source == "" || !strings.Contains(tc.query, stage.Source) || stage.PipeStage != localOrdinals[stage.Pipeline] {
						t.Fatalf("%s stage %d lost authored ownership/ordinal: %+v", name, i, stage)
					}
					localOrdinals[stage.Pipeline]++
				}
				scopes := map[string]FieldScope{}
				for _, scope := range view.Dataflow.Scopes {
					scopes[scope.ID] = scope
					if scope.Source == "U" && (scope.SourceKind != "as" || scope.Mode != "opaque") {
						t.Fatalf("%s bound alias acquired physical schema lineage: %+v", name, scope)
					}
				}
				rootInput := view.Dataflow.Stages[0].Inputs[0].ScopeID
				first := map[int]bool{}
				for _, stage := range view.Dataflow.Stages {
					if stage.Pipeline == 0 || first[stage.Pipeline] {
						continue
					}
					first[stage.Pipeline] = true
					// Union inputs have their own source; implicit branches inherit the
					// containing operator's input, never its opaque multi-result output.
					pipeline := view.Pipelines[stage.Pipeline]
					if pipeline.Operator == "union" {
						continue
					}
					input := scopes[stage.Inputs[0].ScopeID]
					if pipeline.Source != "" || input.Mode != "inherit" || input.ParentID != rootInput || input.Source != "" {
						t.Fatalf("%s branch inherited wrong rowset: %+v / %+v", name, pipeline, input)
					}
				}
				for _, condition := range view.Conditions {
					if condition.Pipeline != 0 {
						t.Fatalf("%s flattened a branch predicate: %+v", name, condition)
					}
				}
				if baseline == nil {
					baseline = view.Dataflow
				} else if !reflect.DeepEqual(baseline, view.Dataflow) {
					t.Fatalf("%s graph differs between public APIs", name)
				}
			}
		})
	}
}

func TestImplicitInputPipelinesRejectMissingOperatorsAndOtherContexts(t *testing.T) {
	for _, query := range []string{`T | fork ()`, `T | fork (as)`, `T | fork (as | project X)`, `T | facet by X with (as)`, `T | union (as U | project X)`, `T | extend X=(as U | project X)`} {
		t.Run(query, func(t *testing.T) {
			if errs := nativeAsErrors(query); len(errs) == 0 {
				t.Fatal("native grammar accepted invalid/context-free operator pipeline")
			}
			for _, errs := range [][]string{ExtractConditions(query).Errors, AnalyzeQuery(query).Errors} {
				if len(errs) == 0 {
					t.Fatal("public API accepted invalid operator pipeline")
				}
			}
		})
	}
}

// The native grammar can represent mv-apply's implicit-input body. Public
// extraction intentionally retains the existing opaque lowering of this stage.
func TestImplicitMvApplyNativeAndOpaquePublicContract(t *testing.T) {
	for _, query := range []string{`T | mv-apply Z=dynamic([1]) on ()`, `T | mv-apply Z=dynamic([1]) on (as)`} {
		if errors := nativeAsErrors(query); len(errors) == 0 {
			t.Errorf("native grammar accepted malformed mv-apply body: %s", query)
		}
	}
	for _, body := range []string{`as U`, `as U | project X`, `where X == 1 | project X`} {
		query := `T | mv-apply Z=dynamic([1]) on (` + body + `) | where X == 2`
		t.Run(body, func(t *testing.T) {
			if errs := nativeAsErrors(query); len(errs) != 0 {
				t.Fatalf("native grammar: %v", errs)
			}
			parsed, semantic := ExtractConditions(query), AnalyzeQuery(query)
			if len(parsed.Errors)+len(semantic.Errors) != 0 {
				t.Fatalf("public errors: %v / %v", parsed.Errors, semantic.Errors)
			}
			if parsed.Dataflow == nil || parsed.Dataflow.Complete || len(parsed.Pipelines) != 1 || len(parsed.Dataflow.Stages) != 2 || !reflect.DeepEqual(parsed.Dataflow, semantic.Dataflow) {
				t.Fatalf("opaque mv-apply contract changed: %+v", parsed)
			}
			stage := parsed.Dataflow.Stages[0]
			if stage.Command != "mv-apply" || stage.Effect != "opaque" || stage.Source != `mv-apply Z=dynamic([1]) on (`+body+`)` || parsed.Dataflow.Stages[1].PipeStage != 1 {
				t.Fatalf("mv-apply authored stage lost: %+v", parsed.Dataflow.Stages)
			}
			if len(parsed.Conditions) != 1 || parsed.Conditions[0].Field != "X" || parsed.Conditions[0].Value != "2" || parsed.Conditions[0].Pipeline != 0 || parsed.Conditions[0].PipeStage != 1 {
				t.Fatalf("body predicate leaked: %+v", parsed.Conditions)
			}
			wantIncomplete := strings.HasPrefix(body, "where")
			if parsed.ExpressionIncomplete != wantIncomplete || semantic.ExpressionIncomplete != wantIncomplete {
				t.Fatal("mv-apply completeness contract changed")
			}
		})
	}
}

func TestImplicitInputNestedScopesUseContainingStageInput(t *testing.T) {
	query := `T | project X | fork (extend A=X | fork (project A) (project X)) (project X) | where X == 2`
	result := ExtractConditions(query)
	if len(result.Errors) != 0 || result.Dataflow == nil {
		t.Fatalf("nested branch ownership: %+v", result)
	}
	scopes := map[string]FieldScope{}
	for _, scope := range result.Dataflow.Scopes {
		scopes[scope.ID] = scope
	}
	count := 0
	for pipeline, legacy := range result.Pipelines {
		if legacy.Parent < 0 || legacy.Operator != "subquery" || legacy.Source != "" {
			continue
		}
		var first, containing *DataflowStage
		for i := range result.Dataflow.Stages {
			stage := &result.Dataflow.Stages[i]
			if stage.Pipeline == pipeline && stage.PipeStage == 0 {
				first = stage
			}
			if stage.Pipeline == legacy.Parent && stage.PipeStage == legacy.PipeStage {
				containing = stage
			}
		}
		if first == nil || containing == nil || len(first.Inputs) != 1 || len(containing.Inputs) != 1 {
			t.Fatalf("missing nested stage: %+v", result.Dataflow)
		}
		input := scopes[first.Inputs[0].ScopeID]
		if input.Mode != "inherit" || input.ParentID != containing.Inputs[0].ScopeID || input.ParentID == containing.OutputScopeID {
			t.Fatalf("branch read containing output instead of input: %+v / %+v", input, containing)
		}
		count++
	}
	if count != 4 || len(result.Conditions) != 1 || result.Conditions[0].Field != "X" || result.Conditions[0].Pipeline != 0 || result.Conditions[0].PipeStage != 2 {
		t.Fatalf("nested stages leaked into outer pipeline: %+v", result)
	}
	if len(result.ComputedFields) != 0 {
		t.Fatalf("branch computed field leaked: %+v", result.ComputedFields)
	}
}

func TestImplicitFilterAliasPreservesColumnAndScalarMeaning(t *testing.T) {
	for _, query := range []string{`T | fork (project filter) (extend X=filter(Y))`, `T | facet by X with (project filter | extend X=filter(Y))`} {
		if errors := nativeAsErrors(query); len(errors) != 0 {
			t.Fatalf("native identifiers: %v", errors)
		}
		result := ExtractConditions(query)
		if len(result.Errors) != 0 || result.ExpressionIncomplete || result.Dataflow == nil {
			t.Fatalf("identifier context: %+v", result)
		}
		for _, stage := range result.Dataflow.Stages {
			if stage.Command == "filter" || stage.Command == "where" {
				t.Fatalf("invented filter from column/call: %+v", stage)
			}
		}
	}
	for _, query := range []string{`T | fork (filter) (take 5)`, `T | facet by X with (filter)`} {
		if errors := nativeAsErrors(query); len(errors) == 0 {
			t.Errorf("native accepted operand-free filter: %s", query)
		}
		if len(ExtractConditions(query).Errors) == 0 || len(AnalyzeQuery(query).Errors) == 0 {
			t.Errorf("public accepted operand-free filter: %s", query)
		}
	}
}

func TestImplicitInputPipelinesRespectCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	query := `T | fork (as U | project X) (filter X == 1) | union U`
	for _, result := range []any{ExtractConditionsContext(ctx, query), AnalyzeQueryContext(ctx, query)} {
		encoded, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors     []string       `json:"errors"`
			Dataflow   *QueryDataflow `json:"dataflow"`
			Pipelines  []Pipeline     `json:"pipelines"`
			Conditions []Condition    `json:"conditions"`
		}
		if err := json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) == 0 || view.Dataflow != nil || len(view.Pipelines) != 0 || len(view.Conditions) != 0 {
			t.Fatalf("canceled extraction published partial branch graph: %s", encoded)
		}
	}
}

// The nine promoted oracle witnesses have no let declarations. Enabling
// declaration metadata must therefore preserve their public inventories and
// conservative graph, not expose branch predicates as root conditions.
func assertImplicitSourceBindingAPIs(t *testing.T, query string, sources []string) {
	t.Helper()
	var baseline *QueryDataflow
	for _, api := range []struct {
		name   string
		result any
	}{
		{"extract", ExtractConditions(query)},
		{"extract context", ExtractConditionsContext(context.Background(), query)},
		{"analyze", AnalyzeQuery(query)},
		{"analyze context", AnalyzeQueryContext(context.Background(), query)},
		{"extract declarations", ExtractConditionsWithDeclarations(query)},
		{"extract declarations context", ExtractConditionsWithDeclarationsContext(context.Background(), query)},
		{"analyze declarations", AnalyzeQueryWithDeclarations(query)},
		{"analyze declarations context", AnalyzeQueryWithDeclarationsContext(context.Background(), query)},
	} {
		encoded, err := json.Marshal(api.result)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors               []string        `json:"errors"`
			DataSources          []string        `json:"data_sources"`
			Dataflow             *QueryDataflow  `json:"dataflow"`
			Conditions           []Condition     `json:"conditions"`
			ExpressionIncomplete bool            `json:"expression_incomplete"`
			Expression           json.RawMessage `json:"expression"`
		}
		if err := json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) != 0 || !reflect.DeepEqual(view.DataSources, sources) {
			t.Fatalf("%s errors/inventory differ: %s", api.name, encoded)
		}
		if view.Dataflow == nil || view.Dataflow.Complete || len(view.Dataflow.Stages) == 0 {
			t.Fatalf("%s invented complete or omitted branch dataflow: %s", api.name, encoded)
		}
		if view.ExpressionIncomplete != strings.Contains(query, "where X in") || len(view.Conditions) != 0 || len(view.Expression) != 0 && string(view.Expression) != "null" {
			t.Fatalf("%s flattened branch predicates: %s", api.name, encoded)
		}
		if baseline == nil {
			baseline = view.Dataflow
		} else if !reflect.DeepEqual(baseline, view.Dataflow) {
			t.Fatalf("%s changed graph when declaration metadata was enabled: %s", api.name, encoded)
		}
	}
}
