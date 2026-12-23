package kql

import (
	"context"
	"strings"
	"testing"
)

// Expected roles are independently frozen before implementation, from the
// documented main syntax and root's bounded feature direction. These drive real
// public parser entry points, not planner helpers or recorded parser output.
type makeSeriesExpectedOutput struct{ field, expression string }

type makeSeriesPublicView struct {
	errors       []string
	flow         *QueryDataflow
	conditions   []Condition
	aggregations []Aggregation
}

func makeSeriesPublicViews(query string) map[string]makeSeriesPublicView {
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	return map[string]makeSeriesPublicView{
		"extract":  {p.Errors, p.Dataflow, p.Conditions, p.Aggregations},
		"semantic": {s.Errors, s.Dataflow, s.Conditions, s.Aggregations},
	}
}

func checkMakeSeriesPublic(t *testing.T, v makeSeriesPublicView, source string, outputs []makeSeriesExpectedOutput) DataflowStage {
	t.Helper()
	if len(v.errors) != 0 || v.flow == nil || !v.flow.Complete {
		t.Fatalf("wanted complete bounded lineage: errors=%v flow=%+v", v.errors, v.flow)
	}
	var stage *DataflowStage
	for i := range v.flow.Stages {
		if v.flow.Stages[i].Command == "make-series" {
			stage = &v.flow.Stages[i]
			break
		}
	}
	if stage == nil || stage.Effect != "project" || stage.Source != source || len(stage.Inputs) != 1 || stage.Inputs[0].QueryPath != "" || len(stage.BindingIDs) != len(outputs) {
		t.Fatalf("authored make-series owner: %+v", stage)
	}
	var scope *FieldScope
	for i := range v.flow.Scopes {
		if v.flow.Scopes[i].ID == stage.OutputScopeID {
			scope = &v.flow.Scopes[i]
			break
		}
	}
	if scope == nil || scope.Mode != "closed" || scope.ParentID != stage.Inputs[0].ScopeID || len(scope.BindingIDs) != len(outputs) || len(scope.RemovedFields) != 0 {
		t.Fatalf("closed output-name inventory: %+v", scope)
	}
	if len(v.aggregations) != 0 {
		t.Fatalf("make-series fabricated summarize metadata: %+v", v.aggregations)
	}
	for i, want := range outputs {
		var binding *FieldBinding
		for j := range v.flow.Bindings {
			if v.flow.Bindings[j].ID == stage.BindingIDs[i] {
				binding = &v.flow.Bindings[j]
				break
			}
		}
		if binding == nil || binding.StageID != stage.ID || binding.Ordinal != i || binding.Kind != "assignment" || binding.Field != want.field || binding.Expression != want.expression || binding.InputScopeID != stage.Inputs[0].ScopeID || binding.DeclaredType != "" || scope.BindingIDs[i] != binding.ID {
			t.Fatalf("output %d expected %+v, got %+v", i, want, binding)
		}
	}
	return *stage
}

func TestMakeSeriesLineagePublic(t *testing.T) {
	for _, tc := range []struct {
		name, query, source string
		outputs             []makeSeriesExpectedOutput
	}{
		{"audited_main", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G", "make-series Series=sum(V) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}}},
		{"no_group", "T | make-series Series=sum(V) on TS step 1h", "make-series Series=sum(V) on TS step 1h", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"TS", "TS"}}},
		{"renamed_main", "T | make-series Total=sum(Amount) on Time step 2h by Department=Dept", "make-series Total=sum(Amount) on Time step 2h by Department=Dept", []makeSeriesExpectedOutput{{"Department", "Dept"}, {"Total", "sum(Amount)"}, {"Time", "Time"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, v := range makeSeriesPublicViews(tc.query) {
				t.Run(api, func(t *testing.T) { checkMakeSeriesPublic(t, v, tc.source, tc.outputs) })
			}
			for i, out := range tc.outputs {
				query := tc.query + " | where " + out.field + "==1"
				for api, v := range makeSeriesPublicViews(query) {
					t.Run(api+"/"+out.field, func(t *testing.T) {
						stage := checkMakeSeriesPublic(t, v, tc.source, tc.outputs)
						if len(v.conditions) != 1 {
							t.Fatalf("expected one owned predicate: %+v", v.conditions)
						}
						c := v.conditions[0]
						if c.Field != out.field || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != stage.BindingIDs[i] || c.FieldBinding.BindingQueryPath != "" {
							t.Fatalf("derived binding incorrectly attributed to row source: %+v", c)
						}
					})
				}
			}
		})
	}
}

func TestMakeSeriesLineagePositiveDurationLiterals(t *testing.T) {
	for _, literal := range []string{"1d", "1h", "30m", "1s", "0.5h", "1ms", "1tick", "1ticks", "1microsecond", "1microseconds", "time(00:00:01)", "timespan(0.00:00:00.001)"} {
		t.Run(literal, func(t *testing.T) {
			source := "make-series Series=sum(V) on TS step " + literal
			for api, v := range makeSeriesPublicViews("T | " + source) {
				t.Run(api, func(t *testing.T) {
					checkMakeSeriesPublic(t, v, source, []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"TS", "TS"}})
				})
			}
		})
	}
}

func TestMakeSeriesHexStepLineage(t *testing.T) {
	for _, tc := range []struct {
		name, query, source string
	}{
		{"lowercase_prefix", "T | make-series Series=sum(V) on Axis step 0xA", "make-series Series=sum(V) on Axis step 0xA"},
		{"decimal_digit", "T | make-series Series=sum(V) on Axis step 0x1", "make-series Series=sum(V) on Axis step 0x1"},
		{"uppercase_prefix", "T | make-series Series=sum(V) on Axis step 0Xf", "make-series Series=sum(V) on Axis step 0Xf"},
		{"alternate_range", "T | make-series Series=sum(V) on Axis in range(0, 100, 0xA)", "make-series Series=sum(V) on Axis in range(0, 100, 0xA)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, v := range makeSeriesPublicViews(tc.query) {
				t.Run(api, func(t *testing.T) {
					checkMakeSeriesPublic(t, v, tc.source, []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}})
				})
			}
		})
	}

	for _, query := range []string{
		"T | make-series Series=sum(V) on Axis step 0x0",
		"T | make-series Series=sum(V) on Axis step 0X00",
		"T | make-series Series=sum(V) on Axis step decimal(10.0)",
		"T | make-series Series=sum(V) on Axis step 0xA+1",
	} {
		t.Run(query, func(t *testing.T) {
			for api, v := range makeSeriesPublicViews(query) {
				t.Run(api, func(t *testing.T) {
					if len(v.errors) != 0 {
						t.Fatalf("unsupported lineage changed syntax acceptance: %v", v.errors)
					}
					if v.flow == nil || v.flow.Complete {
						t.Fatalf("zero hexadecimal step certified: %+v", v.flow)
					}
					found := false
					for _, stage := range v.flow.Stages {
						if stage.Command == "make-series" {
							found = true
							if stage.Effect != "opaque" || len(stage.BindingIDs) != 0 {
								t.Fatalf("zero hexadecimal step published outputs: %+v", stage)
							}
						}
					}
					if !found {
						t.Fatal("zero hexadecimal step lost its opaque source stage")
					}
				})
			}
		})
	}

	query := "T | make-series Series=sum(V) on Axis step 0xA | where Series == 1"
	for api, v := range makeSeriesPublicViews(query) {
		t.Run("downstream/"+api, func(t *testing.T) {
			stage := checkMakeSeriesPublic(t, v, "make-series Series=sum(V) on Axis step 0xA", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}})
			if len(v.conditions) != 1 {
				t.Fatalf("expected one owned predicate: %+v", v.conditions)
			}
			c := v.conditions[0]
			if c.Field != "Series" || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != stage.BindingIDs[0] || c.FieldBinding.BindingQueryPath != "" {
				t.Fatalf("derived binding incorrectly attributed to row source: %+v", c)
			}
		})
	}
}

// These complete retained queries were originally opaque only because their
// hexadecimal step token was excluded. Keep the historical fixture rows intact
// and route exact query equality to an independent positive owner expectation.
func hexStepHistoricalCases() []numericDefaultSeriesCase {
	return []numericDefaultSeriesCase{
		{"integer-step-exclusion/main", "let StartValue=0; let EndValue=10; datatable(Axis:long,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Axis step 0xA | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 0xA", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false},
		{"integer-step-exclusion/range", "let StartValue=0; let EndValue=10; datatable(Axis:long,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Axis in range(StartValue,EndValue,0xA) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(StartValue,EndValue,0xA)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false},
		{"real-step-exclusion/main", "let StartValue=0.0; let EndValue=10.0; datatable(Axis:real,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Axis step 0xA | project Series | where Series == 1", "make-series Series=sum(V) on Axis step 0xA", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false},
		{"real-step-exclusion/range", "let StartValue=0.0; let EndValue=10.0; datatable(Axis:real,V:real,Flag:bool,G:string)[] | make-series Series=sum(V) on Axis in range(StartValue,EndValue,0xA) | project Series | where Series == 1", "make-series Series=sum(V) on Axis in range(StartValue,EndValue,0xA)", []makeSeriesExpectedOutput{{"Series", "sum(V)"}, {"Axis", "Axis"}}, []string{"V", "Axis"}, []string{}, true, false},
	}
}

func hexStepSeriesCheckPromotion(t *testing.T, query string) bool {
	t.Helper()
	for _, tc := range hexStepHistoricalCases() {
		if tc.query == query {
			numericDefaultSeriesCheck(t, tc)
			return true
		}
	}
	return false
}

func TestMakeSeriesLineageUnsupported(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"alternate_range", "T | make-series Series=sum(V) on TS in range(0, 10, 1)"},
		{"complex_argument", "T | make-series Series=sum(V * 2) on TS step 1h by GroupAlias=G"},
		{"missing_alias", "T | make-series sum(V) on TS step 1h by GroupAlias=G"},
		{"wrong_function", "T | make-series Series=take_any(V) on TS step 1h by GroupAlias=G"},
		{"two_metrics", "T | make-series Series=sum(V), Other=sum(G) on TS step 1h by GroupAlias=G"},
		{"two_args", "T | make-series Series=sum(V,G) on TS step 1h by GroupAlias=G"},
		{"complex_axis", "T | make-series Series=sum(V) on TS+1h step 1h by GroupAlias=G"},
		{"complex_group", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G+1"},
		{"unaliased_group", "T | make-series Series=sum(V) on TS step 1h by G"},
		{"two_groups", "T | make-series Series=sum(V) on TS step 1h by GroupAlias=G, Other=H"},
		{"missing_step", "T | make-series Series=sum(V) on TS by GroupAlias=G"},
		{"evaluated_step", "T | make-series Series=sum(V) on TS step 1h+1h by GroupAlias=G"},
		{"integer_step", "T | make-series Series=sum(V) on TS step 1 by GroupAlias=G"},
		{"zero_step", "T | make-series Series=sum(V) on TS step 0h by GroupAlias=G"},
		{"negative_step", "T | make-series Series=sum(V) on TS step -1h by GroupAlias=G"},
		{"grammar_only_month_step", "T | make-series Series=sum(V) on TS step 1M by GroupAlias=G"},
		{"grammar_only_year_step", "T | make-series Series=sum(V) on TS step 1y by GroupAlias=G"},
		{"null_step", "T | make-series Series=sum(V) on TS step timespan(null) by GroupAlias=G"},
		{"zero_long_step", "T | make-series Series=sum(V) on TS step time(00:00:00) by GroupAlias=G"},
		{"wrapped_step", "T | make-series Series=sum(V) on TS step (1h) by GroupAlias=G"},
		{"group_metric_collision", "T | make-series Series=sum(V) on TS step 1h by Series=G"},
		{"metric_axis_collision", "T | make-series TS=sum(V) on TS step 1h by GroupAlias=G"},
		{"default", "T | make-series Series=sum(V) default=0 on TS step 1h by GroupAlias=G"},
		{"from", "T | make-series Series=sum(V) on TS from datetime(2026-01-01) step 1h by GroupAlias=G"},
		{"to", "T | make-series Series=sum(V) on TS to datetime(2026-01-02) step 1h by GroupAlias=G"},
		{"parameter", "T | make-series kind=nonempty Series=sum(V) on TS step 1h by GroupAlias=G"},
		{"scalar_argument", "let V=1; T | make-series Series=sum(V) on TS step 1h by GroupAlias=G"},
		{"scalar_axis", "let TS=datetime(2026-01-01); T | make-series Series=sum(V) on TS step 1h by GroupAlias=G"},
		{"scalar_group", "let G=1; T | make-series Series=sum(V) on TS step 1h by GroupAlias=G"},
		{"scalar_step", "let stride=1h; T | make-series Series=sum(V) on TS step stride by GroupAlias=G"},
		{"shadowed_sum", "let sum=(x:long){x}; T | make-series Series=sum(V) on TS step 1h by GroupAlias=G"},
		{"zero_fractional_step", "T | make-series Series=sum(V) on TS step 0.0h by GroupAlias=G"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if arithmeticGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if multipleGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if integerStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if identifierStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if mainBoundsSeriesCheckPromotion(t, tc.query) || arithmeticSeriesCheckPromotion(t, tc.query) || rangeSeriesCheckPromotion(t, tc.query) {
				return
			}
			for api, v := range makeSeriesPublicViews(tc.query) {
				t.Run(api, func(t *testing.T) {
					// These are syntactically valid unsupported shapes, not malformed inputs.
					if len(v.errors) != 0 {
						t.Fatalf("unsupported syntax changed acceptance: %v", v.errors)
					}
					if v.flow == nil || v.flow.Complete {
						t.Fatalf("unsupported output certified: %+v", v.flow)
					}
					var stage *DataflowStage
					for i := range v.flow.Stages {
						if v.flow.Stages[i].Command == "make-series" {
							stage = &v.flow.Stages[i]
							break
						}
					}
					if stage == nil || stage.Effect != "opaque" || len(stage.BindingIDs) != 0 {
						t.Fatalf("unsupported partial stage: %+v", stage)
					}
					for _, b := range v.flow.Bindings {
						if b.StageID == stage.ID {
							t.Fatalf("unsupported partial binding: %+v", b)
						}
					}
					found := false
					for _, d := range v.flow.Diagnostics {
						if d.StageID == stage.ID && d.Code == "unsupported_stage_dataflow" {
							found = true
						}
					}
					if !found {
						t.Fatalf("opaque stage lacks explicit diagnostic: %+v", v.flow.Diagnostics)
					}
				})
			}
		})
	}
}

func TestMakeSeriesLineageClosedOutput(t *testing.T) {
	for api, v := range makeSeriesPublicViews("T | make-series Series=sum(V) on TS step 1h by GroupAlias=G | where V==1") {
		t.Run(api, func(t *testing.T) {
			if len(v.errors) != 0 || v.flow == nil || v.flow.Complete || len(v.conditions) != 1 || v.conditions[0].FieldBinding == nil || v.conditions[0].FieldBinding.Kind != "absent" || v.conditions[0].SourceField != "" {
				t.Fatalf("input V leaked through series output: %+v", v)
			}
		})
	}
}

func TestMakeSeriesLineageForeignSourceHint(t *testing.T) {
	query := "let F=(X:(V:long,TS:datetime,G:string)){X | make-series Series=sum(V) on TS step 1h by GroupAlias=G}; F(T) | where Series==1"
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	for api, v := range map[string]makeSeriesPublicView{"extract": {p.Errors, p.Dataflow, p.Conditions, p.Aggregations}, "semantic": {s.Errors, s.Dataflow, s.Conditions, s.Aggregations}} {
		t.Run(api, func(t *testing.T) {
			if len(v.errors) != 0 || v.flow == nil || !v.flow.Complete || len(v.conditions) != 1 {
				t.Fatalf("foreign lineage prerequisite: %+v", v)
			}
			c := v.conditions[0]
			if c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != "/binding_graph/invocations/0/body" || !c.IsComputed || c.SourceField != "" {
				t.Fatalf("foreign series source hint: %+v", c)
			}
		})
	}
	if p.BindingGraph == nil || len(p.BindingGraph.Invocations) != 1 || p.BindingGraph.Invocations[0].Body == nil {
		t.Fatalf("missing foreign body: %+v", p.BindingGraph)
	}
	body := p.BindingGraph.Invocations[0].Body
	stage := checkMakeSeriesPublic(t, makeSeriesPublicView{body.Errors, body.Dataflow, body.Conditions, body.Aggregations}, "make-series Series=sum(V) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}})
	if p.Conditions[0].FieldBinding.BindingID != stage.BindingIDs[1] {
		t.Fatalf("foreign output owner mismatch: %+v", p.Conditions[0])
	}
}

// Public Validate accepts source text, not reconstructed results. Like existing
// externaldata specs, this isolated structural boundary uses a real public
// parse, then applies independently specified corruption before finalization.
func TestMakeSeriesLineageValidatorRejectsCorruption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ParseResult)
	}{
		{"false effect", func(r *ParseResult) { r.Dataflow.Stages[0].Effect = "assign" }},
		{"missing axis", func(r *ParseResult) {
			r.Dataflow.Bindings = r.Dataflow.Bindings[:2]
			r.Dataflow.Stages[0].BindingIDs = r.Dataflow.Stages[0].BindingIDs[:2]
			r.Dataflow.Scopes[1].BindingIDs = r.Dataflow.Scopes[1].BindingIDs[:2]
		}},
		{"axis passthrough", func(r *ParseResult) { r.Dataflow.Bindings[2].Kind = "passthrough" }},
		{"output alias read", func(r *ParseResult) { r.Dataflow.Bindings[0].Expression = "GroupAlias" }},
		{"duplicate name", func(r *ParseResult) { r.Dataflow.Bindings[2].Field = "Series" }},
		{"wrong function", func(r *ParseResult) {
			r.Dataflow.Stages[0].Source = "make-series Series=avg(V) on TS step 1h by GroupAlias=G"
		}},
		{"zero step", func(r *ParseResult) {
			r.Dataflow.Stages[0].Source = "make-series Series=sum(V) on TS step 0h by GroupAlias=G"
		}},
		{"physical hint", func(r *ParseResult) { r.Conditions[0].SourceField = "V" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ExtractConditions("T | make-series Series=sum(V) on TS step 1h by GroupAlias=G | where Series==1")
			checkMakeSeriesPublic(t, makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, "make-series Series=sum(V) on TS step 1h by GroupAlias=G", []makeSeriesExpectedOutput{{"GroupAlias", "G"}, {"Series", "sum(V)"}, {"TS", "TS"}})
			tc.change(r)
			budget, cancel := newParseBudget(context.Background(), defaultParseLimits())
			defer cancel()
			defer func() {
				v := recover()
				failure, ok := v.(budgetAbort)
				if !ok || !strings.Contains(failure.err.Error(), "dataflow source unavailable") {
					t.Fatalf("expected controlled structural rejection, got %T %v", v, v)
				}
			}()
			finalizeDataflow(r, budget)
		})
	}
}

func TestMakeSeriesStringTransformGroupLineage(t *testing.T) {
	for _, tc := range []struct{ name, transform, metric string }{
		{"tolower_count", "tolower(G)", "count()"},
		{"toupper_count", "toupper(G)", "count()"},
		{"tolower_sum", "tolower(G)", "sum(V)"},
		{"toupper_sum", "toupper(G)", "sum(V)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := "T | make-series Series=" + tc.metric + " on TS step 1h by Bucket=" + tc.transform + " | where Series == 1 and Bucket == \"x\""
			source := "make-series Series=" + tc.metric + " on TS step 1h by Bucket=" + tc.transform
			outputs := []makeSeriesExpectedOutput{{"Bucket", tc.transform}, {"Series", tc.metric}, {"TS", "TS"}}
			parsed := ExtractConditions(query)
			if parsed.Expression == nil || parsed.Expression.Operator != BooleanAnd || len(parsed.Expression.Children) != 2 || parsed.Expression.Children[0].Operator != BooleanCondition || parsed.Expression.Children[0].ConditionIndex != 0 || parsed.Expression.Children[1].Operator != BooleanCondition || parsed.Expression.Children[1].ConditionIndex != 1 {
				t.Fatalf("expected grouped AND of equality leaves: %+v", parsed.Expression)
			}
			for api, v := range makeSeriesPublicViews(query) {
				t.Run(api, func(t *testing.T) {
					stage := checkMakeSeriesPublic(t, v, source, outputs)
					if len(v.conditions) != 2 || v.conditions[0].Operator != "==" || v.conditions[1].Operator != "==" || v.conditions[0].Negated || v.conditions[1].Negated || v.conditions[0].ValueReference != "" || v.conditions[1].ValueReference != "" || v.conditions[0].Value != "1" || v.conditions[1].Value != "x" || len(v.conditions[0].Alternatives) != 0 || len(v.conditions[1].Alternatives) != 0 || v.conditions[0].Field != "Series" || v.conditions[1].Field != "Bucket" || v.flow == nil {
						t.Fatalf("expected two positive equality leaves: %+v", v.conditions)
					}
					if v.conditions[0].FieldBinding == nil || v.conditions[1].FieldBinding == nil || v.conditions[0].FieldBinding.ScopeID != stage.OutputScopeID || v.conditions[1].FieldBinding.ScopeID != stage.OutputScopeID || v.conditions[0].FieldBinding.BindingID != stage.BindingIDs[1] || v.conditions[1].FieldBinding.BindingID != stage.BindingIDs[0] {
						t.Fatalf("predicate leaves must bind to the exact make-series outputs: %+v", v.conditions)
					}
					if len(stage.Inputs) != 1 {
						t.Fatalf("expected actual upstream input owner: %+v", stage)
					}
					var group *FieldBinding
					for i := range v.flow.Bindings {
						if v.flow.Bindings[i].ID == stage.BindingIDs[0] {
							group = &v.flow.Bindings[i]
						}
					}
					if group == nil || group.InputScopeID != stage.Inputs[0].ScopeID {
						t.Fatalf("transform dependency lost upstream owner: %+v", group)
					}
				})
			}
		})
	}

	t.Run("grouped_or", func(t *testing.T) {
		query := "T | make-series Series=count() on TS step 1h by Bucket=tolower(G) | where Series == 1 or Bucket == \"x\""
		for api, v := range makeSeriesPublicViews(query) {
			t.Run(api, func(t *testing.T) {
				stage := checkMakeSeriesPublic(t, v, "make-series Series=count() on TS step 1h by Bucket=tolower(G)", []makeSeriesExpectedOutput{{"Bucket", "tolower(G)"}, {"Series", "count()"}, {"TS", "TS"}})
				if len(v.conditions) != 2 || v.conditions[0].Operator != "==" || v.conditions[1].Operator != "==" || v.conditions[0].Negated || v.conditions[1].Negated || v.conditions[0].Field != "Series" || v.conditions[1].Field != "Bucket" || v.conditions[0].Value != "1" || v.conditions[1].Value != "x" || len(v.conditions[0].Alternatives) != 0 || len(v.conditions[1].Alternatives) != 0 || v.conditions[0].FieldBinding == nil || v.conditions[1].FieldBinding == nil || v.conditions[0].FieldBinding.ScopeID != stage.OutputScopeID || v.conditions[1].FieldBinding.ScopeID != stage.OutputScopeID || v.conditions[0].FieldBinding.BindingID != stage.BindingIDs[1] || v.conditions[1].FieldBinding.BindingID != stage.BindingIDs[0] {
					t.Fatalf("grouped OR must preserve exact output bindings and values: %+v", v.conditions)
				}
			})
		}
		parsed := ExtractConditions(query)
		if parsed.Expression == nil || parsed.Expression.Operator != BooleanOr || len(parsed.Expression.Children) != 2 || parsed.Expression.Children[0].Operator != BooleanCondition || parsed.Expression.Children[0].ConditionIndex != 0 || parsed.Expression.Children[1].Operator != BooleanCondition || parsed.Expression.Children[1].ConditionIndex != 1 {
			t.Fatalf("expected grouped OR expression: %+v", parsed.Expression)
		}
	})
}

func TestMakeSeriesStringTransformGroupExcluded(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"zero_arguments", "T | make-series Series=count() on TS step 1h by Bucket=tolower()"},
		{"multiple_arguments", "T | make-series Series=count() on TS step 1h by Bucket=tolower(G,H)"},
		{"nested_call", "T | make-series Series=count() on TS step 1h by Bucket=tolower(strcat(G,\"x\"))"},
		{"shadowed", "let tolower=(x:string){x}; T | make-series Series=count() on TS step 1h by Bucket=tolower(G)"},
		{"scalar_input", "let G=\"x\"; T | make-series Series=count() on TS step 1h by Bucket=tolower(G)"},
		{"strcat_non_count", "T | make-series Series=sum(V) on TS step 1h by Bucket=strcat(G, \"x\")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, v := range makeSeriesPublicViews(tc.query) {
				t.Run(api, func(t *testing.T) {
					if v.flow == nil || v.flow.Complete {
						t.Fatalf("excluded string transform certified complete: %+v", v.flow)
					}
				})
			}
		})
	}
}
