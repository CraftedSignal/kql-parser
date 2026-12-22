package kql

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Expected public roles and corruptions were frozen by root before this file or
// product edits (root-plan-and-result-freeze-v1.json). These real API fixtures
// catch missing extrema ownership, leaked inputs, lexical-role broadening, and
// forged derived output authority. They assert no array/type/value semantics.
type extremaObservation struct {
	root    makeSeriesPublicView
	body    *makeSeriesPublicView
	sources []string
}

// The existing neutral makeSeriesPublicView/checkMakeSeriesPublic own the
// shared assertions. This adapter adds typed JSON and invocation-body views.
func extremaViews(t *testing.T, query string) map[string]extremaObservation {
	t.Helper()
	p, s := ExtractConditions(query), AnalyzeQuery(query)
	pj, sj := extremaTypedJSON(t, p), extremaTypedJSON(t, s)
	views := map[string]extremaObservation{}
	for name, r := range map[string]*ParseResult{"extract-dto": p, "extract-json": pj} {
		v := extremaObservation{root: makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, sources: r.DataSources}
		if r.BindingGraph != nil && len(r.BindingGraph.Invocations) == 1 && r.BindingGraph.Invocations[0].Body != nil {
			b := r.BindingGraph.Invocations[0].Body
			v.body = &makeSeriesPublicView{b.Errors, b.Dataflow, b.Conditions, b.Aggregations}
		}
		views[name] = v
	}
	for name, r := range map[string]*SemanticQuery{"semantic-dto": s, "semantic-json": sj} {
		v := extremaObservation{root: makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, sources: r.DataSources}
		if r.BindingGraph != nil && len(r.BindingGraph.Invocations) == 1 && r.BindingGraph.Invocations[0].Body != nil {
			b := r.BindingGraph.Invocations[0].Body
			v.body = &makeSeriesPublicView{b.Errors, b.Dataflow, b.Conditions, b.Aggregations}
		}
		views[name] = v
	}
	return views
}

func extremaTypedJSON[T any](t *testing.T, value T) T {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	// Authored invocation spans are allowed; make-series stage spans are absent
	// from the public schema. Inspect stage objects, not a whole-JSON substring.
	var tree any
	if err = json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	var walk func(any)
	walk = func(node any) {
		switch n := node.(type) {
		case map[string]any:
			if n["command"] == "make-series" {
				if _, exists := n["source_span"]; exists {
					t.Fatal("invented public make-series source_span")
				}
			}
			for _, child := range n {
				walk(child)
			}
		case []any:
			for _, child := range n {
				walk(child)
			}
		}
	}
	walk(tree)
	var result T
	if err = json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func extremaStageScope(t *testing.T, flow *QueryDataflow) (*DataflowStage, *FieldScope) {
	t.Helper()
	if flow == nil {
		t.Fatal("missing dataflow")
	}
	var stage *DataflowStage
	for i := range flow.Stages {
		if flow.Stages[i].Command == "make-series" {
			if stage != nil {
				t.Fatal("multiple make-series fixture owners")
			}
			stage = &flow.Stages[i]
		}
	}
	if stage == nil {
		t.Fatal("missing make-series owner")
	}
	for i := range flow.Scopes {
		if flow.Scopes[i].ID == stage.OutputScopeID {
			return stage, &flow.Scopes[i]
		}
	}
	t.Fatal("missing make-series output scope")
	return nil, nil
}

func extremaRepresented(t *testing.T, v makeSeriesPublicView, source string, outputs []makeSeriesExpectedOutput, absent bool) DataflowStage {
	t.Helper()
	if v.flow == nil {
		t.Fatal("missing represented flow")
	}
	if absent {
		if v.flow.Complete {
			t.Fatal("absent downstream field certified complete")
		}
		// The shared helper also requires whole-query completeness. Absence is
		// checked independently below; adapt only that prerequisite in a shallow
		// view, preserving the original graph and every stage/binding assertion.
		stageView := *v.flow
		stageView.Complete = true
		v.flow = &stageView
	} else if len(v.flow.Diagnostics) != 0 {
		t.Fatalf("unexpected positive diagnostics: %+v", v.flow.Diagnostics)
	}
	stage := checkMakeSeriesPublic(t, v, source, outputs)
	_, scope := extremaStageScope(t, v.flow)
	if stage.Inputs[0].ScopeID == "" || scope.Pipeline != stage.Pipeline {
		t.Fatal("actual input or pipeline lost")
	}
	owners, bindings := 0, 0
	for _, s := range v.flow.Stages {
		if s.OutputScopeID == stage.OutputScopeID {
			owners++
		}
	}
	for _, b := range v.flow.Bindings {
		if b.StageID == stage.ID {
			bindings++
		}
	}
	if owners != 1 || bindings != len(outputs) {
		t.Fatalf("series owner/inventory: owners=%d bindings=%d", owners, bindings)
	}
	return stage
}

type extremaMainCase struct {
	name, query, source      string
	outputs                  []makeSeriesExpectedOutput
	absent, precedingProject bool
}

func extremaMainCases() []extremaMainCase {
	return []extremaMainCase{
		{"min-grouped", "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"min-ungrouped", "T | make-series SeriesMin=min(Value) on Timestamp step 1h", "make-series SeriesMin=min(Value) on Timestamp step 1h", []makeSeriesExpectedOutput{{"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"min-trivia-renamed-quoted", "T | make-series ['Low High']=min( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", "make-series ['Low High']=min( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", []makeSeriesExpectedOutput{{"Team Name", "['Host Name']"}, {"Low High", "min( /* metric */ ['Amount'])"}, {"Event Time", "['Event Time']"}}, false, false},
		{"min-closed-upstream", "T | project Timestamp,Value,Host | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false, true},
		{"min-ignores-unrelated-bindings", "let sum=(x:long){x}; let ['count']=(){1}; let max=(x:long){x}; T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"min-row-binding-precedence", "let Value=1; T | project Timestamp,Value=2,Host | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false, true},
		{"min-closed-output-absence", "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host | where Value==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, true, false},
		{"max-grouped", "T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"max-ungrouped", "T | make-series SeriesMax=max(Value) on Timestamp step 1h", "make-series SeriesMax=max(Value) on Timestamp step 1h", []makeSeriesExpectedOutput{{"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"max-trivia-renamed-quoted", "T | make-series ['Low High']=max( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", "make-series ['Low High']=max( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", []makeSeriesExpectedOutput{{"Team Name", "['Host Name']"}, {"Low High", "max( /* metric */ ['Amount'])"}, {"Event Time", "['Event Time']"}}, false, false},
		{"max-closed-upstream", "T | project Timestamp,Value,Host | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false, true},
		{"max-ignores-unrelated-bindings", "let sum=(x:long){x}; let ['count']=(){1}; let min=(x:long){x}; T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false, false},
		{"max-row-binding-precedence", "let Value=1; T | project Timestamp,Value=2,Host | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false, true},
		{"max-closed-output-absence", "T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host | where Value==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, true, false},
	}
}

// Check the explicitly constructed row input before checking extrema support.
// A bare scalar-name projection is a different, unrepresented input family.
func extremaConstructedInput(t *testing.T, v makeSeriesPublicView) {
	t.Helper()
	if len(v.errors) != 0 || v.flow == nil {
		t.Fatalf("constructed input prerequisites: %+v", v)
	}
	series, _ := extremaStageScope(t, v.flow)
	var project *DataflowStage
	for i := range v.flow.Stages {
		stage := &v.flow.Stages[i]
		if stage.ID == series.ID {
			break
		}
		if stage.Command == "project" {
			if project != nil {
				t.Fatal("multiple preceding project owners")
			}
			project = stage
		}
	}
	if project == nil || project.Source != "project Timestamp,Value=2,Host" || project.Effect != "project" || len(project.Inputs) != 1 || project.Inputs[0].QueryPath != "" || project.Inputs[0].ScopeID == "" || len(project.BindingIDs) != 3 {
		t.Fatalf("constructed row project missing or opaque: %+v", project)
	}
	if len(series.Inputs) != 1 || series.Inputs[0].QueryPath != "" || series.Inputs[0].ScopeID != project.OutputScopeID {
		t.Fatal("series is not reading the constructed project output")
	}
	var scope *FieldScope
	for i := range v.flow.Scopes {
		if v.flow.Scopes[i].ID == project.OutputScopeID {
			scope = &v.flow.Scopes[i]
		}
	}
	if scope == nil || scope.Mode != "closed" || scope.Pipeline != project.Pipeline || scope.ParentID != project.Inputs[0].ScopeID || len(scope.BindingIDs) != 3 {
		t.Fatalf("constructed project scope not closed/owned: %+v", scope)
	}
	for i, want := range []struct{ field, expression, kind string }{{"Timestamp", "Timestamp", "passthrough"}, {"Value", "2", "assignment"}, {"Host", "Host", "passthrough"}} {
		var binding *FieldBinding
		for j := range v.flow.Bindings {
			if v.flow.Bindings[j].ID == project.BindingIDs[i] {
				binding = &v.flow.Bindings[j]
			}
		}
		if binding == nil || binding.StageID != project.ID || binding.Field != want.field || binding.Expression != want.expression || binding.Kind != want.kind || binding.Ordinal != i || binding.InputScopeID != project.Inputs[0].ScopeID || binding.DeclaredType != "" || scope.BindingIDs[i] != binding.ID {
			t.Fatalf("constructed row input %d expected %+v, got %+v", i, want, binding)
		}
	}
}

func TestMakeSeriesExtremaLineagePublicAndJSON(t *testing.T) {
	for _, tc := range extremaMainCases() {
		if tc.absent {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) {
					if strings.HasSuffix(tc.name, "-row-binding-precedence") {
						extremaConstructedInput(t, o.root)
					}
					stage := extremaRepresented(t, o.root, tc.source, tc.outputs, false)
					if len(o.sources) != 1 || o.sources[0] != "T" {
						t.Fatalf("physical source inventory changed: %v", o.sources)
					}
					if tc.precedingProject {
						preceding := ""
						for _, s := range o.root.flow.Stages {
							if s.ID == stage.ID {
								break
							}
							preceding = s.OutputScopeID
						}
						if preceding == "" || stage.Inputs[0].ScopeID != preceding {
							t.Fatal("series detached from actual preceding project")
						}
					}
				})
			}
		})
	}
}

func TestMakeSeriesExtremaLineageClosedOutputAndJSON(t *testing.T) {
	for _, tc := range extremaMainCases() {
		if !tc.absent {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) {
					stage := extremaRepresented(t, o.root, tc.source, tc.outputs, true)
					if len(o.root.conditions) != 1 {
						t.Fatalf("wanted one absent-field predicate: %+v", o.root.conditions)
					}
					c := o.root.conditions[0]
					if c.Field != "Value" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" {
						t.Fatalf("upstream Value leaked through closed output: %+v", c)
					}
					found := false
					for _, d := range o.root.flow.Diagnostics {
						if d.StageID == c.StageID && d.Code == "field_not_in_scope" {
							found = true
						}
					}
					if !found {
						t.Fatal("absent field lacks owned diagnostic")
					}
				})
			}
		})
	}
}

type extremaDownstreamCase struct {
	name, query, source, field string
	ordinal                    int
	outputs                    []makeSeriesExpectedOutput
	foreign                    bool
}

func extremaDownstreamCases() []extremaDownstreamCase {
	return []extremaDownstreamCase{
		{"local-min-Group", "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host | where Group==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "Group", 0, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"local-min-SeriesMin", "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host | where SeriesMin==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "SeriesMin", 1, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"local-min-Timestamp", "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host | where Timestamp==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "Timestamp", 2, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"local-max-Group", "T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host | where Group==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "Group", 0, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"local-max-SeriesMax", "T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host | where SeriesMax==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "SeriesMax", 1, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"local-max-Timestamp", "T | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host | where Timestamp==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "Timestamp", 2, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, false},
		{"foreign-min-Group", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host}; F(T) | where Group==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "Group", 0, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, true},
		{"foreign-min-SeriesMin", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host}; F(T) | where SeriesMin==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "SeriesMin", 1, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, true},
		{"foreign-min-Timestamp", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host}; F(T) | where Timestamp==1", "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", "Timestamp", 2, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, true},
		{"foreign-max-Group", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host}; F(T) | where Group==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "Group", 0, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, true},
		{"foreign-max-SeriesMax", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host}; F(T) | where SeriesMax==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "SeriesMax", 1, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, true},
		{"foreign-max-Timestamp", "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host}; F(T) | where Timestamp==1", "make-series SeriesMax=max(Value) on Timestamp step 1h by Group=Host", "Timestamp", 2, []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMax", "max(Value)"}, {"Timestamp", "Timestamp"}}, true},
	}
}

func extremaCheckDownstream(t *testing.T, o extremaObservation, tc extremaDownstreamCase) {
	t.Helper()
	owner := o.root
	path := ""
	if tc.foreign {
		if o.body == nil {
			t.Fatal("missing invocation body")
		}
		owner = *o.body
		path = "/binding_graph/invocations/0/body"
		if len(owner.conditions) != 0 {
			t.Fatal("caller predicate leaked into body")
		}
	}
	stage := extremaRepresented(t, owner, tc.source, tc.outputs, false)
	if len(o.root.errors) != 0 || o.root.flow == nil || !o.root.flow.Complete || len(o.root.aggregations) != 0 || len(o.root.conditions) != 1 {
		t.Fatalf("downstream prerequisite: %+v", o.root)
	}
	c := o.root.conditions[0]
	if c.Field != tc.field || !c.IsComputed || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingQueryPath != path || c.FieldBinding.BindingID != stage.BindingIDs[tc.ordinal] || c.InputScopeID == "" || c.FieldBinding.ScopeID != c.InputScopeID {
		t.Fatalf("derived binding lost exact owner or acquired physical hint: %+v", c)
	}
	if !tc.foreign && c.InputScopeID != stage.OutputScopeID {
		t.Fatal("local predicate read outside series output")
	}
}

func TestMakeSeriesExtremaLineageDownstreamAndJSON(t *testing.T) {
	for _, tc := range extremaDownstreamCases() {
		t.Run(tc.name, func(t *testing.T) {
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) { extremaCheckDownstream(t, o, tc) })
			}
		})
	}
}

// The grammar allows general function calls (including optional/star arguments),
// keyword aliases, and declared/formal names more broadly than lineage support.
// These are frozen two-tier exclusions, not claims of observed acceptance:
// syntax rejection requires diagnostics and no authoritative series publication;
// accepted queries require opaque/incomplete output and its owned diagnostic.
func extremaUnsupported(t *testing.T, o extremaObservation, body bool) {
	t.Helper()
	syntax := len(o.root.errors) != 0 || o.body != nil && len(o.body.errors) != 0
	if syntax {
		for _, v := range []*makeSeriesPublicView{&o.root, o.body} {
			if v == nil || v.flow == nil {
				continue
			}
			for _, s := range v.flow.Stages {
				if s.Command != "make-series" {
					continue
				}
				if s.Effect == "project" || len(s.BindingIDs) != 0 {
					t.Fatal("syntax rejection published supported series stage")
				}
				for _, b := range v.flow.Bindings {
					if b.StageID == s.ID {
						t.Fatal("syntax rejection retained series binding")
					}
				}
				for _, sc := range v.flow.Scopes {
					if sc.ID == s.OutputScopeID && len(sc.BindingIDs) != 0 {
						t.Fatal("syntax rejection retained output inventory")
					}
				}
			}
		}
		return
	}
	v := o.root
	if body {
		if o.body == nil {
			t.Fatal("accepted formal-shadow fixture lacks body")
		}
		v = *o.body
	}
	if v.flow == nil || v.flow.Complete || o.root.flow == nil || o.root.flow.Complete {
		t.Fatal("excluded series certified complete")
	}
	stage, scope := extremaStageScope(t, v.flow)
	if stage.Effect != "opaque" || scope.Mode != "opaque" || len(stage.BindingIDs) != 0 || len(scope.BindingIDs) != 0 {
		t.Fatal("excluded series retained partial output inventory")
	}
	for _, b := range v.flow.Bindings {
		if b.StageID == stage.ID {
			t.Fatal("excluded series retained owned binding")
		}
	}
	found := false
	for _, d := range v.flow.Diagnostics {
		if d.StageID == stage.ID && d.Code == "unsupported_stage_dataflow" {
			found = true
		}
	}
	if !found {
		t.Fatal("excluded series lacks owned unsupported diagnostic")
	}
}

func TestMakeSeriesExtremaLineageExcludedAndJSON(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		body        bool
	}{
		{"min-missing-argument", "T | make-series M=min() on TS step 1h", false},
		{"min-extra-argument", "T | make-series M=min(V,G) on TS step 1h", false},
		{"min-empty-quoted-argument", "T | make-series M=min(['']) on TS step 1h", false},
		{"min-computed-argument", "T | make-series M=min(V+1) on TS step 1h", false},
		{"min-star-argument", "T | make-series M=min(*) on TS step 1h", false},
		{"min-uppercase-callee", "T | make-series M=MIN(V) on TS step 1h", false},
		{"min-quoted-callee", "T | make-series M=['min'](V) on TS step 1h", false},
		{"min-selected-function-shadow", "let min=(x:long){x}; T | make-series M=min(V) on TS step 1h", false},
		{"min-selected-scalar-shadow", "let min=1; T | make-series M=min(V) on TS step 1h", false},
		{"min-selected-formal-shadow", "let F=(X:(TS:datetime,V:long),min:long){X | make-series M=min(V) on TS step 1h}; F(T,1)", true},
		{"min-scalar-metric", "let V=1; T | make-series M=min(V) on TS step 1h", false},
		{"min-absent-closed-metric", "T | project TS | make-series M=min(V) on TS step 1h", false},
		{"min-keyword-name-slot", "T | make-series count=min(V) on TS step 1h", false},
		{"min-zero-step", "T | make-series M=min(V) on TS step 0h", false},
		{"min-duplicate-output", "T | make-series TS=min(V) on TS step 1h", false},
		{"min-two-metrics", "T | make-series M=min(V),N=sum(V) on TS step 1h", false},
		{"min-variant", "T | make-series M=minif(V,true) on TS step 1h", false},
		{"max-missing-argument", "T | make-series M=max() on TS step 1h", false},
		{"max-extra-argument", "T | make-series M=max(V,G) on TS step 1h", false},
		{"max-empty-quoted-argument", "T | make-series M=max(['']) on TS step 1h", false},
		{"max-computed-argument", "T | make-series M=max(V+1) on TS step 1h", false},
		{"max-star-argument", "T | make-series M=max(*) on TS step 1h", false},
		{"max-uppercase-callee", "T | make-series M=MAX(V) on TS step 1h", false},
		{"max-quoted-callee", "T | make-series M=['max'](V) on TS step 1h", false},
		{"max-selected-function-shadow", "let max=(x:long){x}; T | make-series M=max(V) on TS step 1h", false},
		{"max-selected-scalar-shadow", "let max=1; T | make-series M=max(V) on TS step 1h", false},
		{"max-selected-formal-shadow", "let F=(X:(TS:datetime,V:long),max:long){X | make-series M=max(V) on TS step 1h}; F(T,1)", true},
		{"max-scalar-metric", "let V=1; T | make-series M=max(V) on TS step 1h", false},
		{"max-absent-closed-metric", "T | project TS | make-series M=max(V) on TS step 1h", false},
		{"max-keyword-name-slot", "T | make-series count=max(V) on TS step 1h", false},
		{"max-zero-step", "T | make-series M=max(V) on TS step 0h", false},
		{"max-duplicate-output", "T | make-series TS=max(V) on TS step 1h", false},
		{"max-two-metrics", "T | make-series M=max(V),N=sum(V) on TS step 1h", false},
		{"max-variant", "T | make-series M=maxif(V,true) on TS step 1h", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if arithmeticSeriesCheckPromotion(t, tc.query) {
				return
			}
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) { extremaUnsupported(t, o, tc.body) })
			}
		})
	}
}

// Public Validate accepts source text, not mutated results. This isolated
// finalizer boundary therefore first requires an independently checked real
// public result. A baseline failure stops before any corruption evidence.
func TestMakeSeriesExtremaLineageValidatorCorruptions(t *testing.T) {
	for _, tc := range []string{
		"missing-axis",
		"metric-expression-forgery",
		"metric-count-forgery",
		"metric-passthrough",
		"metric-generated",
		"metric-output-read",
		"metric-type",
		"wrong-output-order",
		"local-physical-hint",
		"foreign-physical-hint",
		"opaque-downgrade",
		"pipeline-owner",
		"competing-stage-owner",
		"unsupported-source",
		"opaque-missing-diagnostic",
	} {
		t.Run(tc, func(t *testing.T) {
			query := "T | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host"
			if tc == "local-physical-hint" {
				query += " | where SeriesMin==1"
			}
			if tc == "foreign-physical-hint" {
				query = "let F=(X:(Timestamp:datetime,Value:long,Host:string)){X | make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host}; F(T) | where SeriesMin==1"
			}
			if tc == "opaque-missing-diagnostic" {
				query = "T | make-series SeriesMin=min(Value,Host) on Timestamp step 1h by Group=Host"
			}
			r := ExtractConditions(query)
			owner := r
			if tc == "foreign-physical-hint" {
				if r.BindingGraph == nil || len(r.BindingGraph.Invocations) != 1 || r.BindingGraph.Invocations[0].Body == nil {
					t.Fatal("foreign corruption fixture lacks body")
				}
				owner = r.BindingGraph.Invocations[0].Body
			}
			v := makeSeriesPublicView{owner.Errors, owner.Dataflow, owner.Conditions, owner.Aggregations}
			if tc == "opaque-missing-diagnostic" {
				if len(r.Errors) != 0 {
					t.Fatal("corruption fixture must be accepted opaque before injection")
				}
				extremaUnsupported(t, extremaObservation{root: v}, false)
			} else {
				extremaRepresented(t, v, "make-series SeriesMin=min(Value) on Timestamp step 1h by Group=Host", []makeSeriesExpectedOutput{{"Group", "Host"}, {"SeriesMin", "min(Value)"}, {"Timestamp", "Timestamp"}}, false)
			}
			stage, scope := extremaStageScope(t, owner.Dataflow)
			var metric *FieldBinding
			for i := range owner.Dataflow.Bindings {
				if owner.Dataflow.Bindings[i].StageID == stage.ID && owner.Dataflow.Bindings[i].Field == "SeriesMin" {
					metric = &owner.Dataflow.Bindings[i]
					break
				}
			}
			if tc != "opaque-missing-diagnostic" && metric == nil {
				t.Fatal("missing baseline metric")
			}
			if tc == "local-physical-hint" || tc == "foreign-physical-hint" {
				path := ""
				if tc == "foreign-physical-hint" {
					path = "/binding_graph/invocations/0/body"
				}
				if len(r.Errors) != 0 || r.Dataflow == nil || !r.Dataflow.Complete || len(r.Conditions) != 1 {
					t.Fatal("hint baseline lacks complete caller predicate")
				}
				c := r.Conditions[0]
				if c.Field != "SeriesMin" || !c.IsComputed || c.SourceField != "" || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.BindingID != metric.ID || c.FieldBinding.BindingQueryPath != path {
					t.Fatal("hint baseline lacks exact derived owner")
				}
			}
			switch tc {
			case "missing-axis":
				axis := stage.BindingIDs[2]
				stage.BindingIDs = stage.BindingIDs[:2]
				scope.BindingIDs = scope.BindingIDs[:2]
				kept := owner.Dataflow.Bindings[:0]
				for _, b := range owner.Dataflow.Bindings {
					if b.ID != axis {
						kept = append(kept, b)
					}
				}
				owner.Dataflow.Bindings = kept
			case "metric-expression-forgery":
				metric.Expression = "min(Host)"
			case "metric-count-forgery":
				stage.Source = "make-series SeriesMin=count() on Timestamp step 1h by Group=Host"
			case "metric-passthrough":
				metric.Kind = "passthrough"
			case "metric-generated":
				metric.Kind = "generated"
			case "metric-output-read":
				metric.InputScopeID = stage.OutputScopeID
			case "metric-type":
				metric.DeclaredType = "dynamic"
			case "wrong-output-order":
				stage.BindingIDs[0], stage.BindingIDs[1] = stage.BindingIDs[1], stage.BindingIDs[0]
				// Scope/stage inventories may share backing storage; copy explicit IDs so
				// this corruption cannot accidentally undo itself through a second swap.
				scope.BindingIDs = append([]string(nil), stage.BindingIDs...)
			case "local-physical-hint", "foreign-physical-hint":
				r.Conditions[0].SourceField = "Value"
			case "opaque-downgrade":
				stage.Effect = "opaque"
			case "pipeline-owner":
				scope.Pipeline++
			case "competing-stage-owner":
				owner.Dataflow.Stages = append(owner.Dataflow.Stages, DataflowStage{ID: "competing-extrema-owner", Pipeline: stage.Pipeline, PipeStage: stage.PipeStage + 1, Command: "take", Source: "take 1", Effect: "retain", Inputs: append([]ScopeReference(nil), stage.Inputs...), OutputScopeID: stage.OutputScopeID})
			case "unsupported-source":
				stage.Source = "make-series SeriesMin=avg(Value) on Timestamp step 1h by Group=Host"
			case "opaque-missing-diagnostic":
				kept := owner.Dataflow.Diagnostics[:0]
				for _, d := range owner.Dataflow.Diagnostics {
					if d.StageID != stage.ID || d.Code != "unsupported_stage_dataflow" {
						kept = append(kept, d)
					}
				}
				owner.Dataflow.Diagnostics = kept
			default:
				t.Fatalf("unhandled frozen corruption %q", tc)
			}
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
