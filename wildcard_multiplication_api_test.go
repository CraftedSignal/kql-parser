package kql

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"
)

const wildcardOriginal = `// Author: Microsoft Azure
// Display name: Storage on managed instances above 90%
// Description: Display all managed instances with storage utilization above 90%.
// Categories: IT & Management Tools
// Resource types: SQL managed instances
// Topic: Utilization

let storage_percentage_threshold = 90;
AzureDiagnostics
| where Category =="ResourceUsageStats"
| summarize (TimeGenerated, calculated_storage_percentage) = arg_max(TimeGenerated, todouble(storage_space_used_mb_s) *100 / todouble (reserved_storage_mb_s))
   by _ResourceId
| where calculated_storage_percentage > storage_percentage_threshold`

func TestWildcardMultiplicationOriginalAllAPIs(t *testing.T) {
	hash := sha256.Sum256([]byte(wildcardOriginal))
	if hex.EncodeToString(hash[:]) != "7a2d7e86eeca34e7cfef63fc4ca9187e0c7e7f7c210f938983b6834bff194677" {
		t.Fatal("original query hash mismatch")
	}
	ctx := context.Background()
	cases := map[string]any{
		"extract": ExtractConditions(wildcardOriginal), "extract-context": ExtractConditionsContext(ctx, wildcardOriginal),
		"extract-declarations": ExtractConditionsWithDeclarations(wildcardOriginal), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, wildcardOriginal),
		"semantic": AnalyzeQuery(wildcardOriginal), "semantic-context": AnalyzeQueryContext(ctx, wildcardOriginal),
		"semantic-declarations": AnalyzeQueryWithDeclarations(wildcardOriginal), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, wildcardOriginal),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors       []string       `json:"errors"`
				Sources      []string       `json:"data_sources"`
				Patterns     []string       `json:"data_source_patterns"`
				Conditions   []Condition    `json:"conditions"`
				Pipelines    []Pipeline     `json:"pipelines"`
				Aggregations []Aggregation  `json:"aggregations"`
				Flow         *QueryDataflow `json:"dataflow"`
				Incomplete   bool           `json:"expression_incomplete"`
				Expression   struct {
					Operator BooleanOperator   `json:"operator"`
					Children []json.RawMessage `json:"children"`
				} `json:"expression"`
				Groups []string `json:"group_by_fields"`
			}
			if err = json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) != 0 || !reflect.DeepEqual(got.Sources, []string{"AzureDiagnostics"}) || len(got.Patterns) != 0 || got.Incomplete {
				t.Fatalf("errors/sources: %+v", got)
			}
			if len(got.Pipelines) != 1 || got.Pipelines[0].Parent != -1 || got.Pipelines[0].Source != "AzureDiagnostics" || got.Pipelines[0].Operators != 3 {
				t.Fatalf("pipelines: %+v", got.Pipelines)
			}
			if got.Expression.Operator != BooleanAnd || len(got.Expression.Children) != 2 || !reflect.DeepEqual(got.Groups, []string{"_ResourceId"}) {
				t.Fatalf("boolean/group: %+v / %v", got.Expression, got.Groups)
			}
			if len(got.Conditions) != 2 {
				t.Fatalf("conditions: %+v", got.Conditions)
			}
			c0, c1 := got.Conditions[0], got.Conditions[1]
			for i, raw := range got.Expression.Children {
				var leaf struct {
					Operator       BooleanOperator   `json:"operator"`
					ConditionIndex *int              `json:"condition_index"`
					Condition      *Condition        `json:"condition"`
					Children       []json.RawMessage `json:"children"`
				}
				if err = json.Unmarshal(raw, &leaf); err != nil {
					t.Fatal(err)
				}
				if leaf.Operator != BooleanCondition || len(leaf.Children) != 0 {
					t.Fatalf("boolean leaf %d: %+v", i, leaf)
				}
				if leaf.ConditionIndex != nil {
					if *leaf.ConditionIndex != i || leaf.Condition != nil {
						t.Fatalf("boolean index %d: %+v", i, leaf)
					}
				} else if leaf.Condition == nil || !reflect.DeepEqual(*leaf.Condition, got.Conditions[i]) {
					t.Fatalf("boolean condition %d: %+v", i, leaf)
				}
			}
			if c0.Field != "Category" || c0.Operator != "==" || c0.Value != "ResourceUsageStats" || c0.Negated || c0.PipeStage != 0 || c0.Pipeline != 0 || c0.RHS == nil || c0.RHS.Kind != OperandString || c0.RHS.Source != `"ResourceUsageStats"` {
				t.Fatalf("first predicate: %+v", c0)
			}
			if c1.Field != "calculated_storage_percentage" || c1.Operator != ">" || c1.Value != "90" || c1.Negated || c1.PipeStage != 2 || c1.Pipeline != 0 || c1.RHS == nil || c1.RHS.Kind != OperandNumber || c1.RHS.Source != "90" || c1.RHS.Binding != "storage_percentage_threshold" {
				t.Fatalf("second predicate: %+v rhs=%+v", c1, c1.RHS)
			}
			if got.Flow == nil || !got.Flow.Complete || len(got.Flow.Stages) != 3 || len(got.Aggregations) != 1 {
				t.Fatalf("flow/aggregate: %+v", got)
			}
			expectedStages := []string{`where Category =="ResourceUsageStats"`, "summarize (TimeGenerated, calculated_storage_percentage) = arg_max(TimeGenerated, todouble(storage_space_used_mb_s) *100 / todouble (reserved_storage_mb_s))\n   by _ResourceId", `where calculated_storage_percentage > storage_percentage_threshold`}
			for i, s := range got.Flow.Stages {
				if s.Source != expectedStages[i] || s.Pipeline != 0 || s.PipeStage != i {
					t.Fatalf("stage %d: %+v", i, s)
				}
			}
			a := got.Aggregations[0]
			if a.Function != "arg_max" || a.Field != "TimeGenerated" || a.PipeStage != 1 || a.Pipeline != 0 || a.Result == nil || !a.Result.Complete || a.Result.Expression != `arg_max(TimeGenerated, todouble(storage_space_used_mb_s) *100 / todouble (reserved_storage_mb_s))` || len(a.Result.Outputs) != 2 {
				t.Fatalf("aggregate: %+v", a)
			}
			if a.Result.Outputs[0].BindingID == a.Result.Outputs[1].BindingID {
				t.Fatal("tuple outputs share a binding")
			}
			first, aggregate, following := got.Flow.Stages[0], got.Flow.Stages[1], got.Flow.Stages[2]
			if len(first.Inputs) != 1 || len(aggregate.Inputs) != 1 || len(following.Inputs) != 1 || first.OutputScopeID != aggregate.Inputs[0].ScopeID || aggregate.OutputScopeID != following.Inputs[0].ScopeID || a.StageID != aggregate.ID {
				t.Fatalf("stage scope edges: %+v", got.Flow.Stages)
			}
			inputFound := false
			for _, scope := range got.Flow.Scopes {
				if scope.ID == first.Inputs[0].ScopeID && scope.Mode == "input" && scope.Source == "AzureDiagnostics" {
					inputFound = true
				}
			}
			if len(aggregate.BindingIDs) < 2 || aggregate.BindingIDs[0] != a.Result.Outputs[0].BindingID || aggregate.BindingIDs[1] != a.Result.Outputs[1].BindingID {
				t.Fatalf("ordered stage bindings: %+v", aggregate.BindingIDs)
			}
			outputFound := false
			for _, scope := range got.Flow.Scopes {
				if scope.ID == aggregate.OutputScopeID && scope.Mode == "closed" && len(scope.BindingIDs) >= 2 && scope.BindingIDs[0] == a.Result.Outputs[0].BindingID && scope.BindingIDs[1] == a.Result.Outputs[1].BindingID {
					outputFound = true
				}
			}
			if !outputFound {
				t.Fatalf("aggregate output scope: %+v", got.Flow.Scopes)
			}
			if !inputFound || c0.StageID != first.ID || c0.InputScopeID != first.Inputs[0].ScopeID || c0.FieldBinding == nil || c0.FieldBinding.Kind != "input" || c0.FieldBinding.ScopeID != first.Inputs[0].ScopeID || c0.FieldBinding.BindingID != "" {
				t.Fatalf("first predicate ownership: %+v", c0)
			}
			if c1.StageID != following.ID || c1.InputScopeID != following.Inputs[0].ScopeID || c1.FieldBinding == nil || c1.FieldBinding.Kind != "binding" || c1.FieldBinding.ScopeID != aggregate.OutputScopeID {
				t.Fatalf("second predicate scope: %+v", c1)
			}
			for i, col := range []string{"TimeGenerated", "calculated_storage_percentage"} {
				o := a.Result.Outputs[i]
				if o.Ordinal != i || o.Column != col || o.BindingID == "" {
					t.Fatalf("output: %+v", o)
				}
				found := false
				for _, b := range got.Flow.Bindings {
					if b.ID == o.BindingID && b.Field == col && b.StageID == a.StageID && b.Kind == "aggregate" && b.InputScopeID == aggregate.Inputs[0].ScopeID {
						found = true
					}
				}
				if !found {
					t.Fatalf("missing binding: %+v", o)
				}
			}
			if c1.FieldBinding == nil || c1.FieldBinding.BindingID != a.Result.Outputs[1].BindingID {
				t.Fatalf("predicate binding: %+v", c1.FieldBinding)
			}
		})
	}
}

func TestWildcardMultiplicationReducedAndMalformed(t *testing.T) {
	q := `T | summarize (mx, val) = arg_max(ts, todouble(used) *100 / todouble(total)) by group | where val > 90`
	p := ExtractConditions(q)
	if len(p.Errors) != 0 || !reflect.DeepEqual(p.DataSources, []string{"T"}) || len(p.DataSourcePatterns) != 0 || len(p.Conditions) != 1 || p.Conditions[0].Field != "val" || p.Conditions[0].Value != "90" || p.Conditions[0].PipeStage != 1 || len(p.Aggregations) != 1 {
		t.Fatalf("reduced: %+v", p)
	}
	requireAggregateResult(t, p, 0, []string{"mx", "val"})
	if p.Conditions[0].FieldBinding == nil || p.Conditions[0].FieldBinding.BindingID != p.Aggregations[0].Result.Outputs[1].BindingID {
		t.Fatalf("reduced binding: %+v", p.Conditions[0])
	}
	if p.Aggregations[0].Result.Expression != `arg_max(ts, todouble(used) *100 / todouble(total))` {
		t.Fatalf("reduced expression: %+v", p.Aggregations[0].Result)
	}
	for _, invalid := range []string{`T | summarize (mx, ) = arg_max(ts,value)`, `T | extend x=value* | where x>90`} {
		if got := ExtractConditions(invalid); len(got.Errors) == 0 {
			t.Errorf("accepted malformed %q: %+v", invalid, got)
		}
	}
}

func TestWildcardMultiplicationSpacingPublicAPIs(t *testing.T) {
	ctx := context.Background()
	for _, spacing := range []string{"*", "* ", " *", " * ", "*\t", "\t*", "*\n", "\n*"} {
		expr := "value" + spacing + "100"
		q := "T | extend scaled=" + expr + " | where scaled>90"
		for name, result := range map[string]any{
			"extract": ExtractConditions(q), "extract-context": ExtractConditionsContext(ctx, q),
			"extract-declarations": ExtractConditionsWithDeclarations(q), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, q),
			"semantic": AnalyzeQuery(q), "semantic-context": AnalyzeQueryContext(ctx, q),
			"semantic-declarations": AnalyzeQueryWithDeclarations(q), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, q),
		} {
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Errors     []string       `json:"errors"`
				Sources    []string       `json:"data_sources"`
				Patterns   []string       `json:"data_source_patterns"`
				Conditions []Condition    `json:"conditions"`
				Flow       *QueryDataflow `json:"dataflow"`
			}
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Errors) != 0 || !reflect.DeepEqual(got.Sources, []string{"T"}) || len(got.Patterns) != 0 || len(got.Conditions) != 1 || got.Conditions[0].Field != "scaled" || got.Conditions[0].Value != "90" || got.Conditions[0].PipeStage != 1 || got.Flow == nil || len(got.Flow.Stages) != 2 || got.Flow.Stages[0].Source != "extend scaled="+expr {
				t.Errorf("spacing %q %s: %+v", spacing, name, got)
			}
		}
	}
}

func TestWildcardMultiplicationUnionSubstringPublicAPIs(t *testing.T) {
	q := `T | extend unionValue = value * 100 | where unionValue > 90`
	ctx := context.Background()
	for name, result := range map[string]any{
		"extract": ExtractConditions(q), "extract-context": ExtractConditionsContext(ctx, q),
		"extract-declarations": ExtractConditionsWithDeclarations(q), "extract-declarations-context": ExtractConditionsWithDeclarationsContext(ctx, q),
		"semantic": AnalyzeQuery(q), "semantic-context": AnalyzeQueryContext(ctx, q),
		"semantic-declarations": AnalyzeQueryWithDeclarations(q), "semantic-declarations-context": AnalyzeQueryWithDeclarationsContext(ctx, q),
	} {
		raw, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Errors     []string       `json:"errors"`
			Sources    []string       `json:"data_sources"`
			Patterns   []string       `json:"data_source_patterns"`
			Conditions []Condition    `json:"conditions"`
			Flow       *QueryDataflow `json:"dataflow"`
		}
		if err = json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Errors) != 0 || !reflect.DeepEqual(got.Sources, []string{"T"}) || len(got.Patterns) != 0 || len(got.Conditions) != 1 || got.Conditions[0].Field != "unionValue" || got.Conditions[0].Value != "90" || got.Flow == nil || len(got.Flow.Stages) != 2 || got.Flow.Stages[0].Source != `extend unionValue = value * 100` {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
