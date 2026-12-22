package kql

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// Frozen before product edits from root-before-implementation-expectations-v1.json.
// Missing admission, lost actual row owner, leaked input columns, callee shadow
// bypass, changed Boolean grouping or physical-row hints must fail. No truth,
// type inference, count values, arrays, coercion or backend execution is tested.
const countifSeriesSource = "make-series Hits=countif(Flag) on T step 1h by Team=Tenant"
const countifSeriesInput = "datatable(Flag:bool,T:datetime,Tenant:string)[true,datetime(2026-01-01),'x']"

func countifSeriesOutputs() []makeSeriesExpectedOutput {
	return []makeSeriesExpectedOutput{{"Team", "Tenant"}, {"Hits", "countif(Flag)"}, {"T", "T"}}
}

// Reuse existing public entry-point, typed-JSON and graph assertion owners.
func countifSeriesEach(t *testing.T, query string, check func(*testing.T, extremaObservation, any)) {
	t.Helper()
	t.Logf("native raw grammar diagnostics (before public shielding): %v", nativeAsErrors(query))
	for i, original := range allQueryAPIs(query) {
		for _, typed := range []bool{false, true} {
			t.Run(fmt.Sprintf("api-%d/json-%v", i, typed), func(t *testing.T) {
				value := original
				switch r := original.(type) {
				case *ParseResult:
					if typed {
						value = extremaTypedJSON(t, r)
					}
				case *SemanticQuery:
					if typed {
						value = extremaTypedJSON(t, r)
					}
				}
				raw, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("query=%s\nraw=%s", query, raw)
				r := legacyParseResult(t, value)
				o := extremaObservation{root: makeSeriesPublicView{r.Errors, r.Dataflow, r.Conditions, r.Aggregations}, sources: r.DataSources}
				if r.BindingGraph != nil && len(r.BindingGraph.Invocations) == 1 && r.BindingGraph.Invocations[0].Body != nil {
					b := r.BindingGraph.Invocations[0].Body
					o.body = &makeSeriesPublicView{b.Errors, b.Dataflow, b.Conditions, b.Aggregations}
				}
				check(t, o, value)
			})
		}
	}
}

func TestMakeSeriesCountifLineagePublicAndJSON(t *testing.T) {
	if errors := nativeAsErrors("Events | make-series Hits=countif(Flag) on T step 1h | where Hits == 1"); len(errors) != 0 {
		t.Fatalf("native main syntax: %v", errors)
	}
	for _, tc := range []struct {
		name, prefix, source string
		outputs              []makeSeriesExpectedOutput
	}{
		{"grouped", countifSeriesInput + " | ", countifSeriesSource, countifSeriesOutputs()},
		{"minimal", "datatable(Flag:bool,T:datetime)[true,datetime(2026-01-01)] | ", "make-series Hits=countif(Flag) on T step 1h", []makeSeriesExpectedOutput{{"Hits", "countif(Flag)"}, {"T", "T"}}},
		{"closed-projection", "Events | project T,Flag,Tenant | ", countifSeriesSource, countifSeriesOutputs()},
		{"row-precedence", "let Flag=false; Events | project T,Flag=true,Tenant | ", countifSeriesSource, countifSeriesOutputs()},
		{"quoted-trivia", "Events | ", "make-series ['Hit Count']=countif( /* predicate */ ['Is Ready']) on ['Event Time'] step 2h by ['Team Name']=['Host Name']", []makeSeriesExpectedOutput{{"Team Name", "['Host Name']"}, {"Hit Count", "countif( /* predicate */ ['Is Ready'])"}, {"Event Time", "['Event Time']"}}},
		{"unrelated-shadow", "let sum=(x:long){x}; let avg=1; let ['count']=(){1}; Events | ", countifSeriesSource, countifSeriesOutputs()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			countifSeriesEach(t, tc.prefix+tc.source, func(t *testing.T, o extremaObservation, _ any) {
				stage := extremaRepresented(t, o.root, tc.source, tc.outputs, false)
				if len(o.root.conditions) != 0 {
					t.Fatal("aggregate predicate became row filter")
				}
				preceding := ""
				for _, s := range o.root.flow.Stages {
					if s.ID == stage.ID {
						break
					}
					preceding = s.OutputScopeID
				}
				if preceding == "" {
					// A direct physical source owns an input scope, not a stage.
					for _, scope := range o.root.flow.Scopes {
						if scope.ID == stage.Inputs[0].ScopeID && scope.Mode == "input" && scope.Source == "Events" && scope.Pipeline == stage.Pipeline {
							preceding = scope.ID
						}
					}
				}
				if preceding == "" || stage.Inputs[0].ScopeID != preceding {
					t.Fatal("lost actual preceding rowset")
				}
			})
		})
	}
}

func TestMakeSeriesCountifLineageDownstreamAndJSON(t *testing.T) {
	countifSeriesEach(t, "datatable(Flag:bool,T:datetime)[true,datetime(2026-01-01)] | make-series Hits=countif(Flag) on T step 1h | where Hits == 1", func(t *testing.T, o extremaObservation, _ any) {
		extremaCheckDownstream(t, o, extremaDownstreamCase{"minimal", "", "make-series Hits=countif(Flag) on T step 1h", "Hits", 0, []makeSeriesExpectedOutput{{"Hits", "countif(Flag)"}, {"T", "T"}}, false})
		if o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
			t.Fatal("minimal equality changed")
		}
	})

	for ordinal, field := range []string{"Team", "Hits", "T"} {
		for _, foreign := range []bool{false, true} {
			query := countifSeriesInput + " | " + countifSeriesSource + " | where " + field + "==1"
			if foreign {
				query = "let F=(X:(T:datetime,Flag:bool,Tenant:string)){X | " + countifSeriesSource + "}; F(" + countifSeriesInput + ") | where " + field + "==1"
			}
			t.Run(fmt.Sprintf("%s/foreign-%v", field, foreign), func(t *testing.T) {
				countifSeriesEach(t, query, func(t *testing.T, o extremaObservation, _ any) {
					extremaCheckDownstream(t, o, extremaDownstreamCase{field, query, countifSeriesSource, field, ordinal, countifSeriesOutputs(), foreign})
					if o.root.conditions[0].Operator != "==" || o.root.conditions[0].Value != "1" {
						t.Fatal("positive equality changed")
					}
				})
			})
		}
	}
}

func TestMakeSeriesCountifLineageGroupedPredicatesAndJSON(t *testing.T) {
	query := countifSeriesInput + " | " + countifSeriesSource + " | where Team == 'x' and (Hits == 1 or T == datetime(2026-01-01))"
	countifSeriesEach(t, query, func(t *testing.T, o extremaObservation, value any) {
		stage := extremaRepresented(t, o.root, countifSeriesSource, countifSeriesOutputs(), false)
		if len(o.root.conditions) != 3 {
			t.Fatal("lost grouped predicate leaves")
		}
		for i, c := range o.root.conditions {
			if c.Field != []string{"Team", "Hits", "T"}[i] || c.Operator != "==" || !c.IsComputed || c.SourceField != "" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "binding" || c.FieldBinding.ScopeID != c.InputScopeID || c.FieldBinding.BindingID != stage.BindingIDs[i] || c.FieldBinding.BindingQueryPath != "" {
				t.Fatalf("grouped leaf owner: %+v", c)
			}
		}
		want := &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanOr, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 1}, {Operator: BooleanCondition, ConditionIndex: 2}}}}}
		expected := fingerprintConditionExpression(want, o.root.conditions)
		switch r := value.(type) {
		case *ParseResult:
			if r.ExpressionIncomplete || r.Expression == nil || !reflect.DeepEqual(fingerprintConditionExpression(r.Expression, r.Conditions), expected) {
				t.Fatalf("authored AND/OR changed: %+v", r.Expression)
			}
		case *SemanticQuery:
			if r.ExpressionIncomplete || r.Expression == nil || !reflect.DeepEqual(fingerprintSemanticExpression(r.Expression), expected) {
				t.Fatalf("semantic AND/OR changed: %+v", r.Expression)
			}
		}
	})
}

func TestMakeSeriesCountifLineageClosedOutputAndJSON(t *testing.T) {
	countifSeriesEach(t, countifSeriesInput+" | "+countifSeriesSource+" | where Flag==true", func(t *testing.T, o extremaObservation, _ any) {
		stage := extremaRepresented(t, o.root, countifSeriesSource, countifSeriesOutputs(), true)
		if len(o.root.conditions) != 1 {
			t.Fatal("lost absent predicate")
		}
		c := o.root.conditions[0]
		if c.Field != "Flag" || c.Operator != "==" || c.InputScopeID != stage.OutputScopeID || c.FieldBinding == nil || c.FieldBinding.Kind != "absent" || c.FieldBinding.BindingID != "" || c.FieldBinding.BindingQueryPath != "" || c.SourceField != "" {
			t.Fatalf("predicate column leaked: %+v", c)
		}
	})
}

func TestMakeSeriesCountifLineageExcludedAndJSON(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		body        bool
	}{
		{"no-argument", "Events | make-series Hits=countif() on T step 1h", false},
		{"two-arguments", "Events | make-series Hits=countif(Flag,Other) on T step 1h", false},
		{"predicate-expression", "Events | make-series Hits=countif(Flag==true) on T step 1h", false},
		{"constant", "Events | make-series Hits=countif(true) on T step 1h", false},
		{"scalar-reference", "let Flag=true; Events | make-series Hits=countif(Flag) on T step 1h", false},
		{"qualified-input", "Events | make-series Hits=countif(bag.Flag) on T step 1h", false},
		{"indexed-input", "Events | make-series Hits=countif(bag['Flag']) on T step 1h", false},
		{"wrapped-input", "Events | make-series Hits=countif((Flag)) on T step 1h", false},
		{"empty-input", "Events | make-series Hits=countif(['']) on T step 1h", false},
		{"uppercase", "Events | make-series Hits=COUNTIF(Flag) on T step 1h", false},
		{"quoted-callee", "Events | make-series Hits=['countif'](Flag) on T step 1h", false},
		{"qualified-callee", "Events | make-series Hits=foo.countif(Flag) on T step 1h", false},
		{"function-shadow", "let countif=(x:bool){x}; Events | make-series Hits=countif(Flag) on T step 1h", false},
		{"scalar-shadow", "let countif=1; Events | make-series Hits=countif(Flag) on T step 1h", false},
		{"formal-shadow", "let F=(X:(T:datetime,Flag:bool),countif:long){X | make-series Hits=countif(Flag) on T step 1h}; F(Events,1)", true},
		{"absent-column", "Events | project T | make-series Hits=countif(Flag) on T step 1h", false},
		{"scalar-axis", "let T=1; Events | make-series Hits=countif(Flag) on T step 1h", false},
		{"scalar-group", "let Tenant='x'; Events | make-series Hits=countif(Flag) on T step 1h by Team=Tenant", false},
		{"automatic-name", "Events | make-series countif(Flag) on T step 1h", false},
		{"keyword-alias", "Events | make-series count=countif(Flag) on T step 1h", false},
		{"duplicate-decoded", "Events | make-series ['T']=countif(Flag) on T step 1h", false},
		{"duplicate-group", "Events | make-series Hits=countif(Flag) on T step 1h by ['Hits']=Tenant", false},
		{"multiple-metrics", "Events | make-series Hits=countif(Flag),Other=count() on T step 1h", false},
		{"multiple-groups", "Events | make-series Hits=countif(Flag) on T step 1h by Team=Tenant,Other=Host", false},
		{"computed-axis", "Events | make-series Hits=countif(Flag) on T+1h step 1h", false},
		{"computed-group", "Events | make-series Hits=countif(Flag) on T step 1h by Team=strcat(Tenant,'x')", false},
		{"missing-step", "Events | make-series Hits=countif(Flag) on T", false},
		{"zero-step", "Events | make-series Hits=countif(Flag) on T step 0h", false},
		{"negative-step", "Events | make-series Hits=countif(Flag) on T step -1h", false},
		{"month-step", "Events | make-series Hits=countif(Flag) on T step 1M", false},
		{"scalar-step", "let stride=1h; Events | make-series Hits=countif(Flag) on T step stride", false},
		{"default", "Events | make-series Hits=countif(Flag) default=0 on T step 1h", false},
		{"bounds", "Events | make-series Hits=countif(Flag) on T from datetime(2026-01-01) to datetime(2026-01-02) step 1h", false},
		{"options", "Events | make-series kind=nonempty Hits=countif(Flag) on T step 1h", false},
		{"range", "Events | make-series Hits=countif(Flag) on T in range(0,10,1)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if multipleGroupSeriesCheckPromotion(t, tc.query) {
				return
			}
			if numericBoundsSeriesCheckPromotion(t, tc.query) {
				return
			}
			if identifierStepSeriesCheckPromotion(t, tc.query) {
				return
			}
			if mainBoundsSeriesCheckPromotion(t, tc.query) || rangeSeriesCheckPromotion(t, tc.query) {
				return
			}
			countifSeriesEach(t, tc.query, func(t *testing.T, o extremaObservation, _ any) {
				syntax := len(o.root.errors) != 0 || o.body != nil && len(o.body.errors) != 0
				wantSyntax := false
				if syntax != wantSyntax {
					t.Fatalf("syntax classification want %v: %+v", wantSyntax, o)
				}
				extremaUnsupported(t, o, tc.body)
			})
		})
	}
}
