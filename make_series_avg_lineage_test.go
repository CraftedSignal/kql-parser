package kql

import "testing"

// Frozen before production edits from Microsoft's main-syntax specification and
// root-before-implementation-expectations-v1.json. A missing avg planner case,
// wrong output order, leaked input, callee shadow bypass or forged row hint must
// fail these real public DTO and typed-JSON checks. No aggregate values are run.
// Existing extrema helpers own the shared public graph/JSON/ownership assertions.
const avgSeriesSource = "make-series Mean=avg(V) on TS step 1h by Group=G"

func avgSeriesOutputs() []makeSeriesExpectedOutput {
	return []makeSeriesExpectedOutput{{"Group", "G"}, {"Mean", "avg(V)"}, {"TS", "TS"}}
}

func TestMakeSeriesAvgLineagePublicAndJSON(t *testing.T) {
	for _, tc := range []struct {
		name, query, source string
		outputs             []makeSeriesExpectedOutput
		project             bool
	}{
		{"grouped", "T | make-series Mean=avg(V) on TS step 1h by Group=G", avgSeriesSource, avgSeriesOutputs(), false},
		{"ungrouped", "T | make-series Mean=avg(V) on TS step 1h", "make-series Mean=avg(V) on TS step 1h", []makeSeriesExpectedOutput{{"Mean", "avg(V)"}, {"TS", "TS"}}, false},
		{"closed-input", "T | project TS,V,G | make-series Mean=avg(V) on TS step 1h by Group=G", avgSeriesSource, avgSeriesOutputs(), true},
		{"quoted-trivia", "T | make-series ['Mean Value']=avg( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", "make-series ['Mean Value']=avg( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", []makeSeriesExpectedOutput{{"Team Name", "['Host Name']"}, {"Mean Value", "avg( /* metric */ ['Amount'])"}, {"Event Time", "['Event Time']"}}, false},
		{"unrelated-callees", "let sum=(x:long){x}; let min=1; let max=2; let ['count']=(){1}; T | make-series Mean=avg(V) on TS step 1h by Group=G", avgSeriesSource, avgSeriesOutputs(), false},
		{"row-precedence", "let V=1; T | project TS,V=2,G | make-series Mean=avg(V) on TS step 1h by Group=G", avgSeriesSource, avgSeriesOutputs(), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) {
					stage := extremaRepresented(t, o.root, tc.source, tc.outputs, false)
					if len(o.sources) != 1 || o.sources[0] != "T" || len(o.root.conditions) != 0 {
						t.Fatalf("source or predicate inventory: %+v", o)
					}
					if tc.project {
						input := ""
						for _, s := range o.root.flow.Stages {
							if s.Command == "project" {
								input = s.OutputScopeID
							}
						}
						if input == "" || stage.Inputs[0].ScopeID != input {
							t.Fatal("avg detached from preceding project")
						}
					}
				})
			}
		})
	}
}

func TestMakeSeriesAvgLineageDownstreamAndJSON(t *testing.T) {
	for _, tc := range []struct {
		field   string
		ordinal int
	}{{"Group", 0}, {"Mean", 1}, {"TS", 2}} {
		for _, foreign := range []bool{false, true} {
			query := "T | " + avgSeriesSource + " | where " + tc.field + "==1"
			name := "local-" + tc.field
			if foreign {
				query = "let F=(X:(TS:datetime,V:long,G:string)){X | " + avgSeriesSource + "}; F(T) | where " + tc.field + "==1"
				name = "foreign-" + tc.field
			}
			t.Run(name, func(t *testing.T) {
				for api, o := range extremaViews(t, query) {
					t.Run(api, func(t *testing.T) {
						extremaCheckDownstream(t, o, extremaDownstreamCase{name, query, avgSeriesSource, tc.field, tc.ordinal, avgSeriesOutputs(), foreign})
						c := o.root.conditions[0]
						if c.Operator != "==" || c.Value != "1" {
							t.Fatalf("condition changed: %+v", c)
						}
					})
				}
			})
		}
	}
}

func TestMakeSeriesAvgLineageClosedOutputAndJSON(t *testing.T) {
	for api, o := range extremaViews(t, "T | "+avgSeriesSource+" | where V==1") {
		t.Run(api, func(t *testing.T) {
			stage := extremaRepresented(t, o.root, avgSeriesSource, avgSeriesOutputs(), true)
			if len(o.root.conditions) != 1 {
				t.Fatal("missing absent-field condition")
			}
			c := o.root.conditions[0]
			if c.Field != "V" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" {
				t.Fatalf("input V leaked through closed output: %+v", c)
			}
			found := false
			for _, d := range o.root.flow.Diagnostics {
				if d.Code == "field_not_in_scope" && d.StageID == c.StageID {
					found = true
				}
			}
			if !found {
				t.Fatal("missing owned absence diagnostic")
			}
		})
	}
}

func TestMakeSeriesAvgLineageExcludedAndJSON(t *testing.T) {
	// General calls and clause expressions are grammar accepted but outside the
	// finite lineage envelope. Only the deliberately unclosed call is a syntax
	// rejection; it must retain diagnostics without authoritative publication.
	for _, tc := range []struct {
		name, query  string
		body, syntax bool
	}{
		{"missing-argument", "T | make-series Mean=avg() on TS step 1h", false, false},
		{"two-arguments", "T | make-series Mean=avg(V,G) on TS step 1h", false, false},
		{"computed-argument", "T | make-series Mean=avg(V+1) on TS step 1h", false, false},
		{"literal-argument", "T | make-series Mean=avg('V') on TS step 1h", false, false},
		{"empty-column", "T | make-series Mean=avg(['']) on TS step 1h", false, false},
		{"automatic-name", "T | make-series avg(V) on TS step 1h", false, false},
		{"default", "T | make-series Mean=avg(V) default=0 on TS step 1h", false, false},
		{"alternate-range", "T | make-series Mean=avg(V) on TS in range(0,10,1)", false, false},
		{"multiple-metrics", "T | make-series Mean=avg(V),Other=sum(V) on TS step 1h", false, false},
		{"computed-group", "T | make-series Mean=avg(V) on TS step 1h by Group=G+1", false, false},
		{"computed-axis", "T | make-series Mean=avg(V) on TS+1h step 1h", false, false},
		{"zero-step", "T | make-series Mean=avg(V) on TS step 0h", false, false},
		{"nonliteral-step", "let stride=1h; T | make-series Mean=avg(V) on TS step stride", false, false},
		{"duplicate-axis", "T | make-series TS=avg(V) on TS step 1h", false, false},
		{"duplicate-group", "T | make-series Mean=avg(V) on TS step 1h by Mean=G", false, false},
		{"uppercase-callee", "T | make-series Mean=AVG(V) on TS step 1h", false, false},
		{"quoted-callee", "T | make-series Mean=['avg'](V) on TS step 1h", false, false},
		{"selected-function-shadow", "let avg=(x:long){x}; T | make-series Mean=avg(V) on TS step 1h", false, false},
		{"selected-scalar-shadow", "let avg=1; T | make-series Mean=avg(V) on TS step 1h", false, false},
		{"selected-formal-shadow", "let F=(X:(TS:datetime,V:long),avg:long){X | make-series Mean=avg(V) on TS step 1h}; F(T,1)", true, false},
		{"scalar-metric", "let V=1; T | make-series Mean=avg(V) on TS step 1h", false, false},
		{"scalar-axis", "let TS=1; T | make-series Mean=avg(V) on TS step 1h", false, false},
		{"scalar-group", "let G=1; T | make-series Mean=avg(V) on TS step 1h by Group=G", false, false},
		{"absent-closed-metric", "T | project TS | make-series Mean=avg(V) on TS step 1h", false, false},
		{"keyword-name", "T | make-series count=avg(V) on TS step 1h", false, false},
		{"other-aggregate", "T | make-series Mean=avgif(V,true) on TS step 1h", false, false},
		{"unclosed-call", "T | make-series Mean=avg(V on TS step 1h", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if arithmeticGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if identifierStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if arithmeticSeriesCheckPromotion(t, tc.query) || rangeSeriesCheckPromotion(t, tc.query) {
				return
			}
			for api, o := range extremaViews(t, tc.query) {
				t.Run(api, func(t *testing.T) {
					syntax := len(o.root.errors) != 0 || o.body != nil && len(o.body.errors) != 0
					if syntax != tc.syntax {
						t.Fatalf("syntax classification: want %v, got errors %v", tc.syntax, o.root.errors)
					}
					extremaUnsupported(t, o, tc.body)
				})
			}
		})
	}
}
