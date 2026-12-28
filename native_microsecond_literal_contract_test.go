package kql

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"testing"
)

//go:embed testdata/native_microsecond_literal_expectations.json
var nativeMicrosecondLiteralExpectations embed.FS

type nativeMicrosecondLiteralCase struct {
	ID                  string                               `json:"id"`
	Query               string                               `json:"query"`
	ScalarTexts         []string                             `json:"scalar_texts"`
	Fact                bool                                 `json:"fact"`
	Form                string                               `json:"form"`
	Operator            string                               `json:"operator"`
	Source              string                               `json:"source"`
	Quantity            string                               `json:"quantity"`
	Unit                string                               `json:"unit"`
	Ticks               string                               `json:"ticks"`
	TicksAbsent         bool                                 `json:"ticks_absent"`
	RootOperator        string                               `json:"root_operator"`
	PipeStages          []int                                `json:"pipe_stages"`
	ConditionPipeStages []int                                `json:"condition_pipe_stages"`
	ExpectComplete      bool                                 `json:"expect_complete"`
	Conditions          []nativeMicrosecondExpectedCondition `json:"conditions"`
}

type nativeMicrosecondExpectedCondition struct {
	Field          string `json:"field"`
	Operator       string `json:"operator"`
	Value          string `json:"value"`
	RHSKind        string `json:"rhs_kind"`
	RHSType        string `json:"rhs_type"`
	RHSSource      string `json:"rhs_source"`
	RHSValue       string `json:"rhs_value"`
	ValueReference string `json:"value_reference"`
}

type nativeMicrosecondLiteralFixture struct {
	TickRatePerUnit int                            `json:"tick_rate_per_unit"`
	Cases           []nativeMicrosecondLiteralCase `json:"cases"`
}

func readNativeMicrosecondLiteralFixture(t *testing.T) nativeMicrosecondLiteralFixture {
	t.Helper()
	data, err := nativeMicrosecondLiteralExpectations.ReadFile("testdata/native_microsecond_literal_expectations.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture nativeMicrosecondLiteralFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture
}

func TestNativeMicrosecondLiteralPublicContract(t *testing.T) {
	fixture := readNativeMicrosecondLiteralFixture(t)
	rates := map[string]int{"microsecond": fixture.TickRatePerUnit, "microseconds": fixture.TickRatePerUnit, "ms": 10000, "tick": 1, "h": 36000000000}
	for _, tc := range fixture.Cases {
		t.Run(tc.ID, func(t *testing.T) {
			result := ExtractConditions(tc.Query)
			scalars := nativeMicrosecondScalars(result)
			texts := make([]string, len(scalars))
			stages := make([]int, len(scalars))
			for i, scalar := range scalars {
				texts[i] = scalar.Text
				stages[i] = scalar.PipeStage
			}
			if tc.ScalarTexts != nil {
				if !reflect.DeepEqual(texts, tc.ScalarTexts) {
					t.Errorf("authored scalar leaves = %#v, want %#v", texts, tc.ScalarTexts)
				}
			}
			if tc.PipeStages != nil && !reflect.DeepEqual(stages, tc.PipeStages) {
				t.Errorf("scalar pipe-stage ownership = %#v, want %#v", stages, tc.PipeStages)
			}
			conditionStages := make([]int, len(result.Conditions))
			for i, condition := range result.Conditions {
				conditionStages[i] = condition.PipeStage
			}
			if tc.ConditionPipeStages != nil && !reflect.DeepEqual(conditionStages, tc.ConditionPipeStages) {
				t.Errorf("condition pipe-stage ownership = %#v, want %#v", conditionStages, tc.ConditionPipeStages)
			}
			if tc.Fact {
				if len(result.Errors) != 0 || result.ExpressionIncomplete {
					t.Errorf("complete authored duration query has errors=%v incomplete=%t", result.Errors, result.ExpressionIncomplete)
				}
				if tc.RootOperator != "" && (result.Expression == nil || string(result.Expression.Operator) != tc.RootOperator) {
					t.Errorf("Boolean owner = %v, want %q", result.Expression, tc.RootOperator)
				}
			}
			if tc.ExpectComplete && (len(result.Errors) != 0 || result.ExpressionIncomplete) {
				t.Errorf("expected complete public parse, got errors=%v incomplete=%t", result.Errors, result.ExpressionIncomplete)
			}
			if tc.Conditions != nil {
				if len(result.Conditions) != len(tc.Conditions) {
					t.Errorf("got %d conditions, want %d: %+v", len(result.Conditions), len(tc.Conditions), result.Conditions)
				} else {
					for i, want := range tc.Conditions {
						got := result.Conditions[i]
						if got.Field != want.Field || got.Operator != want.Operator || got.Value != want.Value || got.ValueReference != want.ValueReference {
							t.Errorf("condition %d identity = field:%q operator:%q value:%q value_reference:%q, want %q / %q / %q / %q", i, got.Field, got.Operator, got.Value, got.ValueReference, want.Field, want.Operator, want.Value, want.ValueReference)
						}
						if got.RHS == nil || string(got.RHS.Kind) != want.RHSKind || got.RHS.Type != want.RHSType || got.RHS.Source != want.RHSSource || got.RHS.Value != want.RHSValue {
							t.Errorf("condition %d typed RHS = %+v, want kind:%q type:%q source:%q value:%q", i, got.RHS, want.RHSKind, want.RHSType, want.RHSSource, want.RHSValue)
						}
					}
				}
			}
			facts := nativeMicrosecondFacts(scalars)
			if !tc.Fact {
				if len(facts) != 0 {
					t.Errorf("source-role control produced relative-time fact(s): %+v", facts)
				}
				return
			}
			if len(facts) != 1 {
				t.Fatalf("got %d relative-time facts, want one; result=%+v", len(facts), result)
			}
			fact := facts[0]
			if string(fact.Form) != tc.Form || fact.Field != "TimeGenerated" || fact.Operator != tc.Operator {
				t.Errorf("relative-time identity = form:%q field:%q operator:%q, want %q / TimeGenerated / %q", fact.Form, fact.Field, fact.Operator, tc.Form, tc.Operator)
			}
			if string(fact.Duration.Kind) != "typed" || fact.Duration.Type != "timespan" || fact.Duration.Source != tc.Source {
				t.Errorf("typed duration = kind:%q type:%q source:%q, want typed timespan source %q", fact.Duration.Kind, fact.Duration.Type, fact.Duration.Source, tc.Source)
			}
			if tc.TicksAbsent {
				if fact.DurationTicks != "" {
					t.Errorf("plural native literal acquired duration ticks %q", fact.DurationTicks)
				}
			} else {
				rate, ok := rates[tc.Unit]
				if !ok {
					t.Fatalf("fixture has no independently declared integer tick rate for unit %q", tc.Unit)
				}
				wantTicks, ok := nativeMicrosecondExpectedTicks(tc.Quantity, rate)
				if !ok || wantTicks != tc.Ticks {
					t.Fatalf("fixture arithmetic %s × %d = %q (in-domain=%t), contradicts authored ticks %q", tc.Quantity, rate, wantTicks, ok, tc.Ticks)
				}
				if fact.DurationTicks != wantTicks {
					t.Errorf("duration ticks = %q, want independently computed %q", fact.DurationTicks, wantTicks)
				}
			}
		})
	}
}

func nativeMicrosecondScalars(result *ParseResult) []*ScalarPredicate {
	var scalars []*ScalarPredicate
	var visit func(*ConditionExpression)
	visit = func(node *ConditionExpression) {
		if node == nil {
			return
		}
		if node.Scalar != nil {
			scalars = append(scalars, node.Scalar)
			return
		}
		for _, child := range node.Children {
			visit(child)
		}
	}
	if result.Expression != nil {
		visit(result.Expression)
	} else {
		for _, fragment := range result.ExpressionFragments {
			visit(fragment)
		}
	}
	return scalars
}

func nativeMicrosecondFacts(scalars []*ScalarPredicate) []*RelativeTimePredicate {
	var facts []*RelativeTimePredicate
	for _, scalar := range scalars {
		if scalar != nil && scalar.RelativeTime != nil {
			facts = append(facts, scalar.RelativeTime)
		}
	}
	return facts
}

func nativeMicrosecondExpectedTicks(quantity string, ticksPerUnit int) (string, bool) {
	value, err := strconv.ParseUint(quantity, 10, 64)
	if err != nil || ticksPerUnit <= 0 || value > math.MaxUint64/uint64(ticksPerUnit) {
		return "", false
	}
	return strconv.FormatUint(value*uint64(ticksPerUnit), 10), true
}

func TestNativeMicrosecondLiteralOracleRejectsReturnedValueMutation(t *testing.T) {
	fixture := readNativeMicrosecondLiteralFixture(t)
	var selected *nativeMicrosecondLiteralCase
	for i := range fixture.Cases {
		if fixture.Cases[i].Unit == "microsecond" && fixture.Cases[i].Ticks != "" {
			selected = &fixture.Cases[i]
			break
		}
	}
	if selected == nil {
		t.Fatal("fixture has no singular microsecond expected-value case")
	}
	facts := nativeMicrosecondFacts(nativeMicrosecondScalars(ExtractConditions(selected.Query)))
	if len(facts) != 1 {
		t.Fatalf("selected case produced %d facts, want one", len(facts))
	}
	encoded, err := json.Marshal(facts[0])
	if err != nil {
		t.Fatal(err)
	}
	var mutated map[string]any
	if err := json.Unmarshal(encoded, &mutated); err != nil {
		t.Fatal(err)
	}
	mutated["duration_ticks"] = "deliberately-corrupted"
	if mismatch := nativeRelativeDurationTickMismatch(mutated, selected.Ticks); mismatch == "" {
		t.Fatalf("oracle accepted deliberate returned-value mutation for %s: %s", selected.ID, fmt.Sprint(mutated))
	}
}
