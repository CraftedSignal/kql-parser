package kql

import (
	"context"
	"strings"
	"testing"
)

// The datetime/date/timespan BETWEEN overload treats its upper operand as a
// duration from the lower bound, not as an independent value to compare <=.
// https://learn.microsoft.com/en-us/kusto/query/between-operator
func TestBetweenDurationAmbiguityPreservesScalar(t *testing.T) {
	for _, bounds := range []string{`RangeStart .. 3d`, `RangeStart .. -3d`, `RangeStart .. time(3d)`, `RangeStart .. timespan(3d)`, `RangeStart .. RangeEnd`,
		`datetime(2007-07-27) .. 3d`,
		`datetime(2007-07-27) .. RangeEnd`,
		`RangeStart + 1d .. 3d`,
		`RangeStart .. RangeEnd + 1d`,
	} {
		for _, operator := range []string{"between", "!between"} {
			predicate := `Stamp ` + operator + ` (` + bounds + `)`
			for _, form := range []struct {
				input, op string
				negated   bool
			}{{predicate, "scalar", false}, {`not(` + predicate + `)`, "scalar", true}, {predicate + ` or Marker == 1`, "or", false}, {`not(` + predicate + ` or Marker == 1)`, "and", true}} {
				query := `T | where ` + form.input
				for name, parse := range map[string]func(string) *ParseResult{"extract": ExtractConditions, "context": func(q string) *ParseResult { return ExtractConditionsContext(context.Background(), q) }} {
					r := parse(query)
					if len(r.Errors) != 0 || r.Expression == nil || string(r.Expression.Operator) != form.op {
						t.Fatalf("%s %s: %+v errors%v", name, query, r.Expression, r.Errors)
					}
					leaf := r.Expression
					if len(leaf.Children) > 0 {
						leaf = leaf.Children[0]
					}
					if leaf.Scalar == nil || leaf.Scalar.Text != predicate || leaf.Scalar.Negated != form.negated {
						t.Errorf("%s lost duration range %s: %+v", name, query, leaf)
					}
					want := 0
					if strings.Contains(form.input, "Marker") {
						want = 1
					}
					if len(r.Conditions) != want || want == 1 && (r.Conditions[0].Field != "Marker" || r.Conditions[0].Negated != form.negated) {
						t.Errorf("%s fabricated bounds %s: %+v", name, query, r.Conditions)
					}
				}
				for name, analyze := range map[string]func(string) *SemanticQuery{"analyze": AnalyzeQuery, "context": func(q string) *SemanticQuery { return AnalyzeQueryContext(context.Background(), q) }} {
					r := analyze(query)
					if len(r.Errors) != 0 || r.Expression == nil || string(r.Expression.Operator) != form.op {
						t.Fatalf("%s %s: %+v errors%v", name, query, r.Expression, r.Errors)
					}
					leaf := r.Expression
					if len(leaf.Children) > 0 {
						leaf = leaf.Children[0]
					}
					if leaf.Scalar == nil || leaf.Scalar.Text != predicate || leaf.Scalar.Negated != form.negated {
						t.Errorf("%s lost scalar %s: %+v", name, query, leaf)
					}
				}
			}
		}
	}
}

func TestBetweenDefiniteOrdinaryBoundsRemainConditions(t *testing.T) {
	for _, bounds := range []string{`1 .. 3`, `datetime(2007-07-27) .. datetime(2007-07-30)`, `1d .. 3d`, `time(1d) .. timespan(3d)`, `RangeStart .. 3`, `1 .. RangeEnd`, `1d .. RangeEnd`} {
		for _, operator := range []string{"between", "!between"} {
			q := `T | where Value ` + operator + ` (` + bounds + `)`
			r := ExtractConditions(q)
			if len(r.Errors) != 0 || len(r.Conditions) != 2 || r.Conditions[0].Field != "Value" || r.Conditions[0].Operator != ">=" || r.Conditions[1].Operator != "<=" || r.Conditions[0].Negated != (operator == "!between") {
				t.Errorf("ordinary range changed %s: %+v errors%v", q, r.Conditions, r.Errors)
			}
		}
	}
}
