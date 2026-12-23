package kql

import (
	"reflect"
	"testing"
)

func TestMakeSeriesStrcatGroupLineage(t *testing.T) {
	query := `T | make-series Series=count() on TS step 1h by Bucket=strcat(G, "x") | where Series == 1 and Bucket == "x"`
	source := `make-series Series=count() on TS step 1h by Bucket=strcat(G, "x")`
	want := []makeSeriesExpectedOutput{{"Bucket", `strcat(G, "x")`}, {"Series", "count()"}, {"TS", "TS"}}
	for api, v := range makeSeriesPublicViews(query) {
		t.Run(api, func(t *testing.T) {
			stage := checkMakeSeriesPublic(t, v, source, want)
			if len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID == stage.OutputScopeID {
				t.Fatalf("group source must use actual input scope: %+v", stage)
			}
			if len(v.conditions) != 2 {
				t.Fatalf("expected two output predicates: %+v", v.conditions)
			}
			for i, field := range []string{"Series", "Bucket"} {
				c := v.conditions[i]
				if c.Field != field || c.Operator != "==" || c.Negated || c.ValueReference != "" || len(c.Alternatives) != 0 || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.BindingID != stage.BindingIDs[map[string]int{"Bucket": 0, "Series": 1}[field]] {
					t.Fatalf("predicate %d does not bind to make-series output: %+v", i, c)
				}
			}
		})
	}
	p := ExtractConditions(query)
	if p.Expression == nil || p.Expression.Operator != BooleanAnd || len(p.Expression.Children) != 2 || p.Expression.Children[0].Operator != BooleanCondition || p.Expression.Children[1].Operator != BooleanCondition {
		t.Fatalf("expected structural AND of equality leaves: %+v", p.Expression)
	}
	plan, ok := makeSeriesOutputs(source, newTestParseBudget(t))
	if !ok || !reflect.DeepEqual(plan.groupInputs, [][]string{{"G"}}) {
		t.Fatalf("expected ordered group leaf G, got %+v (ok=%v)", plan.groupInputs, ok)
	}
}

func TestMakeSeriesStrcatGroupShadowAndControls(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		complete    bool
	}{
		{"shadowed", `let strcat=(x:string,y:string){x}; T | make-series Series=count() on TS step 1h by Bucket=strcat(G, "x")`, false},
		{"non-count-metric", `T | make-series Series=sum(G) on TS step 1h by Bucket=strcat(G, "x")`, false},
		{"arithmetic", `T | make-series Series=count() on TS step 1h by Bucket=G+1`, true},
		{"bin", `T | make-series Series=count() on TS step 1h by Bucket=bin(G, 2)`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, v := range makeSeriesPublicViews(tc.query) {
				t.Run(api, func(t *testing.T) {
					if tc.complete {
						checkMakeSeriesPublic(t, v, `make-series Series=count() on TS step 1h by Bucket=`+map[string]string{"arithmetic": "G+1", "bin": "bin(G, 2)"}[tc.name], []makeSeriesExpectedOutput{{"Bucket", map[string]string{"arithmetic": "G+1", "bin": "bin(G, 2)"}[tc.name]}, {"Series", "count()"}, {"TS", "TS"}})
					} else if v.flow == nil || v.flow.Complete {
						t.Fatalf("unsupported strcat case must withhold completeness: %+v", v.flow)
					}
				})
			}
		})
	}
}

func TestMakeSeriesStrcatGroupTypedJSON(t *testing.T) {
	query := `T | make-series Series=count() on TS step 1h by Bucket=strcat(G, "x")`
	source := `make-series Series=count() on TS step 1h by Bucket=strcat(G, "x")`
	want := []makeSeriesExpectedOutput{{"Bucket", `strcat(G, "x")`}, {"Series", "count()"}, {"TS", "TS"}}
	for api, observation := range extremaViews(t, query) {
		t.Run(api, func(t *testing.T) { checkMakeSeriesPublic(t, observation.root, source, want) })
	}
}

func TestMakeSeriesReplaceStringGroupLineage(t *testing.T) {
	query := `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", "x") | where Series == 1 and Bucket == "x"`
	source := `make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", "x")`
	want := []makeSeriesExpectedOutput{{"Bucket", `replace_string(G, "_", "x")`}, {"Series", "count()"}, {"TS", "TS"}}
	for api, observation := range extremaViews(t, query) {
		t.Run(api, func(t *testing.T) {
			stage := checkMakeSeriesPublic(t, observation.root, source, want)
			if len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID == stage.OutputScopeID {
				t.Fatalf("group source must use actual input scope: %+v", stage)
			}
			if len(observation.root.conditions) != 2 {
				t.Fatalf("expected two output predicates: %+v", observation.root.conditions)
			}
			for i, field := range []string{"Series", "Bucket"} {
				c := observation.root.conditions[i]
				if c.Field != field || c.Operator != "==" || c.Negated || c.ValueReference != "" || len(c.Alternatives) != 0 || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.BindingID != stage.BindingIDs[map[string]int{"Bucket": 0, "Series": 1}[field]] {
					t.Fatalf("predicate %d does not bind to make-series output: %+v", i, c)
				}
			}
		})
	}
	p := ExtractConditions(query)
	if p.Expression == nil || p.Expression.Operator != BooleanAnd || len(p.Expression.Children) != 2 || p.Expression.Children[0].Operator != BooleanCondition || p.Expression.Children[1].Operator != BooleanCondition {
		t.Fatalf("expected structural AND of equality leaves: %+v", p.Expression)
	}
	plan, ok := makeSeriesOutputs(source, newTestParseBudget(t))
	if !ok || !reflect.DeepEqual(plan.groupInputs, [][]string{{"G"}}) {
		t.Fatalf("expected ordered group leaf G, got %+v (ok=%v)", plan.groupInputs, ok)
	}
}

func TestMakeSeriesReplaceStringGroupControls(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"zero-args", `T | make-series Series=count() on TS step 1h by Bucket=replace_string()`},
		{"two-args", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_")`},
		{"four-args", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", "x", "y")`},
		{"nested-first", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(tolower(G), "_", "x")`},
		{"computed-first", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G+H, "_", "x")`},
		{"dynamic-lookup", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, H, "x")`},
		{"dynamic-rewrite", `T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", H)`},
		{"shadowed", `let replace_string=(x:string,y:string,z:string){x}; T | make-series Series=count() on TS step 1h by Bucket=replace_string(G, "_", "x")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, observation := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) {
					if observation.root.flow == nil || observation.root.flow.Complete {
						t.Fatalf("unsupported replace_string case must withhold completeness: %+v", observation.root.flow)
					}
				})
			}
		})
	}
	query := `T | make-series Series=sum(V) on TS step 1h by Bucket=replace_string(G, "_", "x")`
	for api, v := range makeSeriesPublicViews(query) {
		t.Run("non-count/"+api, func(t *testing.T) {
			checkMakeSeriesPublic(t, v, `make-series Series=sum(V) on TS step 1h by Bucket=replace_string(G, "_", "x")`, []makeSeriesExpectedOutput{{"Bucket", `replace_string(G, "_", "x")`}, {"Series", "sum(V)"}, {"TS", "TS"}})
		})
	}
}
