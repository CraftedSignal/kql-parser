package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type tupleFunctionView struct {
	Errors     []string
	Warnings   []string
	Dataflow   *QueryDataflow
	Conditions []Condition
}

func tupleFunctionPublicViews(t *testing.T, query string) map[string]tupleFunctionView {
	t.Helper()
	views := make(map[string]tupleFunctionView)
	for name, model := range map[string]any{"extract": ExtractConditions(query), "extract context": ExtractConditionsContext(context.Background(), query), "analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query)} {
		encoded, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		var view tupleFunctionView
		if err = json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		views[name] = view
	}
	return views
}

// Microsoft documents seven series_stats outputs. The reference binder renames
// only the first output for a simple assignment and adds the remaining members:
// https://github.com/microsoft/Kusto-Query-Language/blob/18b93df72dfc77f9bd396e87412fc2ff35a090e2/src/Kusto.Language/Binder/Binder_Projection.cs
func TestTupleFunctionAliasedOutputsAreOpaque(t *testing.T) {
	for _, command := range []string{"extend", "project"} {
		query := `T | ` + command + ` Min=series_stats(x) | where series_stats_x_max==9`
		for api, v := range tupleFunctionPublicViews(t, query) {
			if len(v.Errors) > 0 || v.Dataflow == nil || len(v.Dataflow.Stages) != 2 {
				t.Fatalf("%s: %+v", api, v)
			}
			stage := v.Dataflow.Stages[0]
			if v.Dataflow.Complete || stage.Effect != "opaque" || len(stage.BindingIDs) != 0 || len(v.Dataflow.Bindings) != 0 {
				t.Fatalf("%s claims incomplete tuple as one column: %+v", api, v.Dataflow)
			}
			if stage.Source != command+` Min=series_stats(x)` || len(stage.Inputs) != 1 || stage.Inputs[0].ScopeID != v.Dataflow.Scopes[0].ID {
				t.Fatalf("%s changed authored input/source: %+v", api, stage)
			}
			if len(v.Conditions) != 1 || v.Conditions[0].FieldBinding == nil || v.Conditions[0].FieldBinding.Kind != "unknown" || v.Conditions[0].IsComputed || v.Conditions[0].SourceField != "" {
				t.Fatalf("%s fabricated generated member provenance: %+v", api, v.Conditions)
			}
			if !strings.Contains(strings.Join(v.Warnings, "\n"), "unsupported_stage_dataflow") {
				t.Fatalf("%s missing bounded diagnostic: %+v", api, v)
			}
		}
	}
}

func TestTupleFunctionInventoryAndDeclarationForms(t *testing.T) {
	// Function return definitions are pinned in tuple_function_output.go. Each
	// call has a documented tuple result; no generated names are guessed here.
	for _, call := range []string{
		`series_stats(x)`, `series_fft(x)`, `series_ifft(x)`, `series_fit_poly(x)`,
		`series_fit_line(x)`, `series_fit_2lines(x)`, `series_periods_detect(x,2,100,3)`,
		`series_periods_validate(x,10)`, `series_decompose(x)`,
		`series_decompose_anomalies(x)`, `series_decompose_forecast(x,1)`,
		`array_sort_asc(x,y)`, `array_sort_desc(x,y)`, `array_sort_asc(x,flag)`, `array_sort_asc(x,y,true)`,
	} {
		for _, cmd := range []string{"extend", "project"} {
			query := `T | ` + cmd + ` Result=` + call
			for api, v := range tupleFunctionPublicViews(t, query) {
				if len(v.Errors) > 0 || v.Dataflow == nil || v.Dataflow.Complete || v.Dataflow.Stages[0].Effect != "opaque" || len(v.Dataflow.Bindings) != 0 {
					t.Fatalf("%s %s: %+v", api, query, v)
				}
			}
		}
	}
	for _, declaration := range []string{`Result=((series_stats(x)))`, `['Odd Name']=series_stats(x)`, `series_stats(x) as Result`, `Safe=1, Result=series_stats(x), Tail=2`} {
		for _, cmd := range []string{"extend", "project"} {
			query := `T | ` + cmd + ` ` + declaration
			for api, v := range tupleFunctionPublicViews(t, query) {
				if len(v.Errors) > 0 || v.Dataflow == nil || v.Dataflow.Complete || len(v.Dataflow.Bindings) != 0 || v.Dataflow.Stages[0].Source != cmd+` `+declaration {
					t.Fatalf("%s %s: %+v", api, query, v)
				}
			}
		}
	}
}

func TestTupleFunctionSingleOutputControls(t *testing.T) {
	for _, call := range []string{
		`series_stats_dynamic(x)`, `series_fit_line_dynamic(x)`, `series_fit_2lines_dynamic(x)`,
		`series_outliers(x)`, `series_decompose_forecast_custom(x)`, `strlen(x)`,
		`tostring(series_stats(x))`, `array_sort_asc(x)`, `array_sort_desc(x)`,
		`array_sort_asc(x,true)`, `array_sort_desc(x,(false))`,
		`array_sort_asc(x,y)[1]`, `SERIES_STATS(x)`, `database("db").series_stats(x)`,
	} {
		for _, cmd := range []string{"extend", "project"} {
			query := `T | ` + cmd + ` Result=` + call + ` | where Result==1`
			for api, v := range tupleFunctionPublicViews(t, query) {
				if len(v.Errors) > 0 || v.Dataflow == nil || !v.Dataflow.Complete || len(v.Dataflow.Bindings) != 1 || v.Dataflow.Bindings[0].Expression != call || len(v.Conditions) != 1 || v.Conditions[0].FieldBinding == nil || v.Conditions[0].FieldBinding.Kind != "binding" {
					t.Fatalf("%s scalar/unknown control %s: %+v", api, query, v)
				}
			}
		}
	}
}

func TestTupleFunctionPreservesHistoricalAndLaterBindings(t *testing.T) {
	query := `T | extend Prior=1 | where Prior==1 | extend R=series_stats(x) | extend Later=2 | where Later==2 and Prior==1`
	for api, v := range tupleFunctionPublicViews(t, query) {
		if len(v.Errors) > 0 || v.Dataflow == nil || v.Dataflow.Complete || len(v.Dataflow.Bindings) != 2 || len(v.Conditions) != 3 {
			t.Fatalf("%s: %+v", api, v)
		}
		if v.Conditions[0].FieldBinding.Kind != "binding" || v.Conditions[0].FieldBinding.BindingID != v.Dataflow.Bindings[0].ID || v.Conditions[1].FieldBinding.Kind != "binding" || v.Conditions[1].FieldBinding.BindingID != v.Dataflow.Bindings[1].ID || v.Conditions[2].FieldBinding.Kind != "unknown" {
			t.Fatalf("%s leaked/erased scope: %+v", api, v.Conditions)
		}
		if v.Dataflow.Stages[2].Source != `extend R=series_stats(x)` || v.Dataflow.Stages[2].Inputs[0].ScopeID != v.Dataflow.Stages[1].OutputScopeID {
			t.Fatalf("%s changed read scope/source: %+v", api, v.Dataflow)
		}
	}
}

func TestTupleFunctionNestedChildUsesOwnOpaqueScope(t *testing.T) {
	query := `T | join (U | extend Result=series_stats(x) | where series_stats_x_max==9) on Id`
	for name, model := range map[string]any{"extract": ExtractConditions(query), "extract context": ExtractConditionsContext(context.Background(), query), "analyze": AnalyzeQuery(query), "analyze context": AnalyzeQueryContext(context.Background(), query)} {
		encoded, err := json.Marshal(model)
		if err != nil {
			t.Fatal(err)
		}
		var view struct {
			Errors []string
			Joins  []struct {
				Subsearch *tupleFunctionView
				Subquery  *tupleFunctionView
			}
		}
		if err = json.Unmarshal(encoded, &view); err != nil {
			t.Fatal(err)
		}
		if len(view.Errors) > 0 || len(view.Joins) != 1 {
			t.Fatalf("%s %s", name, encoded)
		}
		child := view.Joins[0].Subsearch
		if child == nil {
			child = view.Joins[0].Subquery
		}
		if child == nil || len(child.Errors) > 0 || child.Dataflow == nil || child.Dataflow.Complete || child.Dataflow.Stages[0].Effect != "opaque" || len(child.Conditions) != 1 || child.Conditions[0].FieldBinding.Kind != "unknown" {
			t.Fatalf("%s child tuple scope lost: %s", name, encoded)
		}
	}
}

func TestTupleFunctionInspectionUsesSharedBudget(t *testing.T) {
	for _, kind := range []string{"cycle", "cancel"} {
		limits := defaultParseLimits()
		limits.maxWork = 24
		ctx, cancelContext := context.WithCancel(context.Background())
		if kind == "cancel" {
			cancelContext()
		}
		budget, cancel := newParseBudget(ctx, limits)
		tree := NewEmptyExpressionContext()
		tree.AddChild(tree)
		func() {
			defer func() {
				got, ok := recover().(budgetAbort)
				if !ok || got.err == nil || !strings.Contains(got.err.Error(), map[string]string{"cycle": "work budget", "cancel": "context canceled"}[kind]) {
					t.Fatalf("%s failed to bound malformed traversal: %v", kind, got)
				}
			}()
			unrepresentedTupleFunctionOutput(tree, budget)
		}()
		cancel()
		cancelContext()
	}
	const query = `T | extend Safe=1, R=series_stats(x), Tail=2 | where R>0`
	b, cancel := newParseBudget(context.Background(), defaultParseLimits())
	_ = extractConditionsInternal(query, b)
	work := b.work
	cancel()
	for _, short := range []bool{false, true} {
		limits := defaultParseLimits()
		limits.maxWork = work
		if short {
			limits.maxWork--
		}
		got := extractConditionsContext(context.Background(), query, limits)
		if short {
			if len(got.Errors) == 0 || got.Dataflow != nil || !strings.Contains(got.Errors[0], "work budget") {
				t.Fatalf("partial graph escaped budget: %+v", got)
			}
		} else if len(got.Errors) > 0 || got.Dataflow == nil || got.Dataflow.Complete {
			t.Fatalf("exact work boundary rejected: %+v", got)
		}
	}
}

func TestTupleFunctionMaterializedOwnerAndShadowing(t *testing.T) {
	query := `materialize(U | project First=series_stats(x)) | where series_stats_x_max==9`
	for api, v := range tupleFunctionPublicViews(t, query) {
		if len(v.Errors) > 0 || v.Dataflow == nil || v.Dataflow.Complete || len(v.Conditions) != 1 || v.Conditions[0].FieldBinding == nil || v.Conditions[0].FieldBinding.Kind != "unknown" {
			t.Fatalf("%s materialized tuple schema: %+v", api, v)
		}
	}
	// The parser does not resolve UDF return types. A local declaration with a
	// known tuple built-in spelling cannot make its output inventory trustworthy.
	query = `let series_stats=(v:dynamic){v}; T | extend R=series_stats(x)`
	for api, v := range tupleFunctionPublicViews(t, query) {
		if len(v.Errors) > 0 || v.Dataflow == nil || v.Dataflow.Complete {
			t.Fatalf("%s unresolved shadow must stay conservative: %+v", api, v)
		}
	}
}
