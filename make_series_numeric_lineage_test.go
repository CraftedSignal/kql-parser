package kql

import (
	"strings"
	"testing"
)

// Frozen before production edits from root-before-implementation-expectations-v1.json.
// Missing admission, changed expression/order/rowset owner, leaked input columns,
// selected-callee shadow bypass and physical-row hints must fail these public
// DTO/typed-JSON cases. Aggregate values, array types and execution are not run.
// Existing extrema helpers own shared public graph, JSON and binding assertions.
var numericSeriesCallees = []string{"dcount", "stdev", "variance", "variancep"}

func TestMakeSeriesNumericLineagePublicAndJSON(t *testing.T) {
	for _, fn := range numericSeriesCallees {
		source := "make-series Metric=" + fn + "(V) on TS step 1h by Group=G"
		outputs := []makeSeriesExpectedOutput{{"Group", "G"}, {"Metric", fn + "(V)"}, {"TS", "TS"}}
		for _, tc := range []struct {
			name, prefix, source string
			outputs              []makeSeriesExpectedOutput
			project              bool
		}{
			{"grouped", "T | ", source, outputs, false},
			{"ungrouped", "T | ", "make-series Metric=" + fn + "(V) on TS step 1h", []makeSeriesExpectedOutput{{"Metric", fn + "(V)"}, {"TS", "TS"}}, false},
			{"closed-input", "T | project TS,V,G | ", source, outputs, true},
			{"quoted-trivia", "T | ", "make-series ['Metric Value']=" + fn + "( /* metric */ ['Amount']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", []makeSeriesExpectedOutput{{"Team Name", "['Host Name']"}, {"Metric Value", fn + "( /* metric */ ['Amount'])"}, {"Event Time", "['Event Time']"}}, false},
			{"unrelated-callees", "let sum=(x:long){x}; let avg=1; let min=2; let max=3; let ['count']=(){1}; T | ", source, outputs, false},
			{"row-precedence", "let V=1; T | project TS,V=2,G | ", source, outputs, true},
		} {
			t.Run(fn+"/"+tc.name, func(t *testing.T) {
				for api, o := range extremaViews(t, tc.prefix+tc.source) {
					t.Run(api, func(t *testing.T) {
						stage := extremaRepresented(t, o.root, tc.source, tc.outputs, false)
						if len(o.sources) != 1 || o.sources[0] != "T" || len(o.root.conditions) != 0 {
							t.Fatalf("source/predicate inventory: %+v", o)
						}
						if tc.project {
							var project *DataflowStage
							for i := range o.root.flow.Stages {
								s := &o.root.flow.Stages[i]
								if s.Command == "project" {
									project = s
								}
							}
							if project == nil || project.Effect != "project" || len(project.BindingIDs) != 3 || stage.Inputs[0].ScopeID != project.OutputScopeID {
								t.Fatalf("actual preceding rowset lost: %+v", project)
							}
							if tc.name == "row-precedence" {
								found := false
								for _, b := range o.root.flow.Bindings {
									if b.ID == project.BindingIDs[1] && b.StageID == project.ID && b.Field == "V" && b.Kind == "assignment" && b.Expression == "2" {
										found = true
									}
								}
								if !found {
									t.Fatal("constructed V row assignment lost")
								}
							}
						}
					})
				}
			})
		}
	}
}

func TestMakeSeriesNumericLineageDownstreamAndJSON(t *testing.T) {
	for _, fn := range numericSeriesCallees {
		source := "make-series Metric=" + fn + "(V) on TS step 1h by Group=G"
		outputs := []makeSeriesExpectedOutput{{"Group", "G"}, {"Metric", fn + "(V)"}, {"TS", "TS"}}
		for ordinal, field := range []string{"Group", "Metric", "TS"} {
			for _, foreign := range []bool{false, true} {
				name := fn + "/local/" + field
				query := "T | " + source + " | where " + field + "==1"
				if foreign {
					name = fn + "/foreign/" + field
					query = "let F=(X:(TS:datetime,V:long,G:string)){X | " + source + "}; F(T) | where " + field + "==1"
				}
				t.Run(name, func(t *testing.T) {
					for api, o := range extremaViews(t, query) {
						t.Run(api, func(t *testing.T) {
							extremaCheckDownstream(t, o, extremaDownstreamCase{name, query, source, field, ordinal, outputs, foreign})
							c := o.root.conditions[0]
							if c.Operator != "==" || c.Value != "1" {
								t.Fatalf("positive equality changed: %+v", c)
							}
						})
					}
				})
			}
		}
	}
}

func TestMakeSeriesNumericLineageClosedOutputAndJSON(t *testing.T) {
	for _, fn := range numericSeriesCallees {
		source := "make-series Metric=" + fn + "(V) on TS step 1h by Group=G"
		outputs := []makeSeriesExpectedOutput{{"Group", "G"}, {"Metric", fn + "(V)"}, {"TS", "TS"}}
		t.Run(fn, func(t *testing.T) {
			for api, o := range extremaViews(t, "T | "+source+" | where V==1") {
				t.Run(api, func(t *testing.T) {
					stage := extremaRepresented(t, o.root, source, outputs, true)
					if len(o.root.conditions) != 1 {
						t.Fatal("missing absent-field condition")
					}
					c := o.root.conditions[0]
					if c.Field != "V" || c.Operator != "==" || c.Value != "1" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" {
						t.Fatalf("input V leaked through series: %+v", c)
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
		})
	}
}

func TestMakeSeriesNumericLineageExcludedAndJSON(t *testing.T) {
	// Every general call/clause below is grammar accepted but wholly opaque.
	// Only the unclosed call is a grammar rejection; these are distinct outcomes.
	for _, fn := range numericSeriesCallees {
		for _, tc := range []struct {
			name, template string
			body, syntax   bool
		}{
			{"zero-arguments", "T | make-series Metric=FUNC() on TS step 1h", false, false},
			{"two-arguments", "T | make-series Metric=FUNC(V,2) on TS step 1h", false, false},
			{"computed-argument", "T | make-series Metric=FUNC(V+1) on TS step 1h", false, false},
			{"literal-argument", "T | make-series Metric=FUNC('V') on TS step 1h", false, false},
			{"empty-column", "T | make-series Metric=FUNC(['']) on TS step 1h", false, false},
			{"automatic-name", "T | make-series FUNC(V) on TS step 1h", false, false},
			{"default", "T | make-series Metric=FUNC(V) default=0 on TS step 1h", false, false},
			{"alternate-range", "T | make-series Metric=FUNC(V) on TS in range(0,10,1)", false, false},
			{"multiple-metrics", "T | make-series Metric=FUNC(V),Other=sum(V) on TS step 1h", false, false},
			{"computed-axis", "T | make-series Metric=FUNC(V) on TS+1h step 1h", false, false},
			{"computed-group", "T | make-series Metric=FUNC(V) on TS step 1h by Group=G+1", false, false},
			{"zero-step", "T | make-series Metric=FUNC(V) on TS step 0h", false, false},
			{"nonliteral-step", "let stride=1h; T | make-series Metric=FUNC(V) on TS step stride", false, false},
			{"duplicate-axis", "T | make-series TS=FUNC(V) on TS step 1h", false, false},
			{"duplicate-group", "T | make-series Metric=FUNC(V) on TS step 1h by Metric=G", false, false},
			{"uppercase-callee", "T | make-series Metric=UPPER(V) on TS step 1h", false, false},
			{"quoted-callee", "T | make-series Metric=['FUNC'](V) on TS step 1h", false, false},
			{"selected-function-shadow", "let FUNC=(x:long){x}; T | make-series Metric=FUNC(V) on TS step 1h", false, false},
			{"selected-scalar-shadow", "let FUNC=1; T | make-series Metric=FUNC(V) on TS step 1h", false, false},
			{"selected-formal-shadow", "let F=(X:(TS:datetime,V:long),FUNC:long){X | make-series Metric=FUNC(V) on TS step 1h}; F(T,1)", true, false},
			{"scalar-metric", "let V=1; T | make-series Metric=FUNC(V) on TS step 1h", false, false},
			{"scalar-axis", "let TS=1; T | make-series Metric=FUNC(V) on TS step 1h", false, false},
			{"scalar-group", "let G=1; T | make-series Metric=FUNC(V) on TS step 1h by Group=G", false, false},
			{"absent-closed-metric", "T | project TS | make-series Metric=FUNC(V) on TS step 1h", false, false},
			{"keyword-name", "T | make-series count=FUNC(V) on TS step 1h", false, false},
			{"other-aggregate", "T | make-series Metric=take_any(V) on TS step 1h", false, false},
			{"unclosed-call", "T | make-series Metric=FUNC(V on TS step 1h", false, true},
		} {
			query := strings.ReplaceAll(strings.ReplaceAll(tc.template, "FUNC", fn), "UPPER", strings.ToUpper(fn))
			t.Run(fn+"/"+tc.name, func(t *testing.T) {
				if arithmeticGroupSeriesCheckPromotion(t, query) {
					return
				}
				if numericBoundsSeriesCheckPromotion(t, query) {
					return
				}
				if identifierStepSeriesCheckPromotion(t, query) {
					return
				}
				if arithmeticSeriesCheckPromotion(t, query) || rangeSeriesCheckPromotion(t, query) {
					return
				}
				for api, o := range extremaViews(t, query) {
					t.Run(api, func(t *testing.T) {
						syntax := len(o.root.errors) != 0 || o.body != nil && len(o.body.errors) != 0
						if syntax != tc.syntax {
							t.Fatalf("syntax classification: want %v, got %v", tc.syntax, o.root.errors)
						}
						extremaUnsupported(t, o, tc.body)
					})
				}
			})
		}
	}
}
