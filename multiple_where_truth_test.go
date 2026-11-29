package kql_test

import (
	"context"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	kql "github.com/craftedsignal/kql-parser"
)

// Consecutive WHERE stages retain only rows satisfying every stage. The
// authored AST below supplies expected truth independently of parser trees,
// normalized condition lists, expression remapping, and Boolean simplification.
// Contracts: https://learn.microsoft.com/en-us/kusto/query/where-operator
// https://learn.microsoft.com/en-us/kusto/query/logical-operators
// https://learn.microsoft.com/en-us/kusto/query/not-function
// This is deliberately a finite, non-null numeric/Boolean subset, not a live
// Kusto comparison or an evaluator for arbitrary KQL, nulls, or transformations.
func TestMultipleWhereTruth(t *testing.T) {
	a, b, c, d := whereAtom(0, 1), whereAtom(1, 1), whereAtom(2, 1), whereAtom(3, 1)
	cases := []struct {
		name   string
		stages []*whereTruthAST
	}{
		{"stage conjunction", []*whereTruthAST{a, b}},
		{"first stage OR", []*whereTruthAST{whereOr(a, b), c}},
		{"second stage OR", []*whereTruthAST{a, whereOr(b, c)}},
		{"NOT OR then OR", []*whereTruthAST{whereNot(whereOr(a, b)), whereOr(c, d)}},
		{"OR then NOT AND", []*whereTruthAST{whereOr(a, b), whereNot(whereAnd(c, d))}},
		{"nested NOT parentheses", []*whereTruthAST{whereNot(whereAnd(whereOr(a, b), c)), d}},
		{"double NOT", []*whereTruthAST{whereNot(whereNot(whereOr(a, b))), whereNot(c)}},
		{"same field alternatives across stages", []*whereTruthAST{whereOr(whereAtom(0, 0), a), whereOr(a, whereAtom(0, 0)), whereAtom(0, 0)}},
		{"negated scalars", []*whereTruthAST{whereNot(whereOr(a, whereBool(false))), whereNot(whereAnd(b, whereBool(true)))}},
		{"no condition leaves", []*whereTruthAST{whereOr(whereBool(true), whereBool(false)), whereNot(whereBool(false)), whereBool(false)}},
	}
	// Fixed seed, at most 32*3 authored trees of depths 4,4,3; at most 77 nodes
	// per generated query. Each public API parses a query once, then all 16 rows
	// are evaluated without further parsing. Keep this active in short/race runs.
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 32; i++ {
		cases = append(cases, struct {
			name   string
			stages []*whereTruthAST
		}{fmt.Sprintf("seed42_%02d", i), []*whereTruthAST{generateWhereTruth(rng, 4), generateWhereTruth(rng, 4), generateWhereTruth(rng, 3)}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var source strings.Builder
			source.WriteString("T")
			for _, stage := range tc.stages {
				source.WriteString(" | where ")
				source.WriteString(stage.source())
			}
			query := source.String()
			expected := [16]bool{}
			for bits := range expected {
				expected[bits] = true
				for _, stage := range tc.stages {
					value := stage.truth(whereTruthRow(bits))
					expected[bits] = expected[bits] && value
				}
			}
			for _, api := range []struct {
				name    string
				extract func(string) *kql.ParseResult
			}{
				{"ExtractConditions", kql.ExtractConditions},
				{"ExtractConditionsContext", func(q string) *kql.ParseResult { return kql.ExtractConditionsContext(context.Background(), q) }},
			} {
				t.Run(api.name, func(t *testing.T) {
					result := api.extract(query)
					if len(result.Errors) != 0 {
						t.Fatalf("query %s: errors %v", query, result.Errors)
					}
					for bits, want := range expected {
						row := whereTruthRow(bits)
						if got := parsedWhereTruth(t, result.Expression, result.Conditions, row); got != want {
							t.Fatalf("query %s\nrow [a b c d]=%v: got %t want %t", query, row, got, want)
						}
					}
				})
			}
			for _, api := range []struct {
				name    string
				analyze func(string) *kql.SemanticQuery
			}{
				{"AnalyzeQuery", kql.AnalyzeQuery},
				{"AnalyzeQueryContext", func(q string) *kql.SemanticQuery { return kql.AnalyzeQueryContext(context.Background(), q) }},
			} {
				t.Run(api.name, func(t *testing.T) {
					result := api.analyze(query)
					if len(result.Errors) != 0 {
						t.Fatalf("query %s: errors %v", query, result.Errors)
					}
					for bits, want := range expected {
						row := whereTruthRow(bits)
						if got := semanticWhereTruth(t, result.Expression, row); got != want {
							t.Fatalf("query %s\nrow [a b c d]=%v: got %t want %t", query, row, got, want)
						}
					}
				})
			}
		})
	}
}

// The authored AST is generated before any parser call. Its enum and numeric
// evaluation do not use parser Boolean operators, conditions or helper code.
type whereTruthKind uint8

const (
	whereNumeric whereTruthKind = iota
	whereConstant
	whereNegation
	whereConjunction
	whereDisjunction
)

type whereTruthAST struct {
	kind        whereTruthKind
	field       int
	number      int64
	boolean     bool
	left, right *whereTruthAST
}

func whereAtom(field int, value int64) *whereTruthAST {
	return &whereTruthAST{kind: whereNumeric, field: field, number: value}
}
func whereBool(value bool) *whereTruthAST { return &whereTruthAST{kind: whereConstant, boolean: value} }
func whereNot(child *whereTruthAST) *whereTruthAST {
	return &whereTruthAST{kind: whereNegation, left: child}
}
func whereAnd(left, right *whereTruthAST) *whereTruthAST {
	return &whereTruthAST{kind: whereConjunction, left: left, right: right}
}
func whereOr(left, right *whereTruthAST) *whereTruthAST {
	return &whereTruthAST{kind: whereDisjunction, left: left, right: right}
}
func generateWhereTruth(rng *rand.Rand, depth int) *whereTruthAST {
	if depth == 0 || rng.Intn(5) == 0 {
		return whereAtom(rng.Intn(4), int64(rng.Intn(2)))
	}
	switch rng.Intn(4) {
	case 0:
		return whereNot(generateWhereTruth(rng, depth-1))
	case 1:
		return whereBool(rng.Intn(2) == 1)
	case 2:
		return whereAnd(generateWhereTruth(rng, depth-1), generateWhereTruth(rng, depth-1))
	default:
		return whereOr(generateWhereTruth(rng, depth-1), generateWhereTruth(rng, depth-1))
	}
}
func (e *whereTruthAST) source() string {
	switch e.kind {
	case whereNumeric:
		return fmt.Sprintf("%c == %d", 'a'+e.field, e.number)
	case whereConstant:
		return strconv.FormatBool(e.boolean)
	case whereNegation:
		return "not(" + e.left.source() + ")"
	case whereConjunction:
		return "(" + e.left.source() + " and " + e.right.source() + ")"
	case whereDisjunction:
		return "(" + e.left.source() + " or " + e.right.source() + ")"
	default:
		panic("invalid authored truth node")
	}
}
func (e *whereTruthAST) truth(row [4]int64) bool {
	switch e.kind {
	case whereNumeric:
		return row[e.field] == e.number
	case whereConstant:
		return e.boolean
	case whereNegation:
		return !e.left.truth(row)
	case whereConjunction:
		return e.left.truth(row) && e.right.truth(row)
	case whereDisjunction:
		return e.left.truth(row) || e.right.truth(row)
	default:
		panic("invalid authored truth node")
	}
}
func whereTruthRow(bits int) [4]int64 {
	var row [4]int64
	for i := range row {
		row[i] = int64((bits >> i) & 1)
	}
	return row
}

// Public-result evaluators fail closed on an unexpected or missing node. They
// only interpret the subset generated above. Alternatives are disjunctions;
// Negated applies to the complete condition, including any alternatives.
func conditionWhereTruth(t *testing.T, c *kql.Condition, row [4]int64) bool {
	t.Helper()
	if c == nil || c.Operator != "==" || len(c.Field) != 1 || c.Field[0] < 'a' || c.Field[0] > 'd' || c.ValueReference != "" {
		t.Fatalf("unexpected numeric condition: %+v", c)
	}
	values := c.Alternatives
	if len(values) == 0 {
		values = []string{c.Value}
	}
	matched := false
	for _, value := range values {
		number, err := strconv.ParseInt(value, 10, 64)
		if err != nil || number < 0 || number > 1 {
			t.Fatalf("unexpected numeric operand %q", value)
		}
		matched = matched || row[int(c.Field[0]-'a')] == number
	}
	if c.Negated {
		return !matched
	}
	return matched
}
func scalarWhereTruth(t *testing.T, scalar *kql.ScalarPredicate) bool {
	t.Helper()
	if scalar == nil || (scalar.Text != "true" && scalar.Text != "false") {
		t.Fatalf("unexpected Boolean scalar: %+v", scalar)
	}
	value := scalar.Text == "true"
	if scalar.Negated {
		return !value
	}
	return value
}
func parsedWhereTruth(t *testing.T, e *kql.ConditionExpression, conditions []kql.Condition, row [4]int64) bool {
	t.Helper()
	if e == nil {
		t.Fatal("missing parsed expression")
	}
	switch e.Operator {
	case kql.BooleanCondition:
		if e.ConditionIndex < 0 || e.ConditionIndex >= len(conditions) {
			t.Fatalf("invalid condition index: %+v", e)
		}
		return conditionWhereTruth(t, &conditions[e.ConditionIndex], row)
	case kql.BooleanScalar:
		return scalarWhereTruth(t, e.Scalar)
	case kql.BooleanAnd, kql.BooleanOr:
		if len(e.Children) == 0 {
			t.Fatalf("empty Boolean group: %+v", e)
		}
		value := e.Operator == kql.BooleanAnd
		for _, child := range e.Children {
			// Evaluate even branches whose truth cannot change the group's result:
			// malformed or unsupported public nodes must not be silently skipped.
			childValue := parsedWhereTruth(t, child, conditions, row)
			if e.Operator == kql.BooleanAnd {
				value = value && childValue
			} else {
				value = value || childValue
			}
		}
		return value
	default:
		t.Fatalf("unexpected parsed operator: %q", e.Operator)
		return false
	}
}
func semanticWhereTruth(t *testing.T, e *kql.SemanticExpression, row [4]int64) bool {
	t.Helper()
	if e == nil {
		t.Fatal("missing semantic expression")
	}
	switch e.Operator {
	case kql.BooleanCondition:
		return conditionWhereTruth(t, e.Condition, row)
	case kql.BooleanScalar:
		return scalarWhereTruth(t, e.Scalar)
	case kql.BooleanAnd, kql.BooleanOr:
		if len(e.Children) == 0 {
			t.Fatalf("empty semantic Boolean group: %+v", e)
		}
		value := e.Operator == kql.BooleanAnd
		for _, child := range e.Children {
			childValue := semanticWhereTruth(t, child, row)
			if e.Operator == kql.BooleanAnd {
				value = value && childValue
			} else {
				value = value || childValue
			}
		}
		return value
	default:
		t.Fatalf("unexpected semantic operator: %q", e.Operator)
		return false
	}
}
