package kql

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Expected syntax comes from Microsoft's dynamic accessor reference and frozen
// QueryGrammar.cs 093c5dcf, not from this parser's normalization output.
func TestNestedDotIndexPublicSource(t *testing.T) {
	for _, predicate := range []string{
		`tostring(bag[tostring(fields.["key"])]) == "Passive"`,
		`tostring(bag[tostring(fields.['key'])]) == "Passive"`,
		`tostring(bag[tostring(fields["key"])]) == "Passive"`,
		`tostring(fields.["key"]) == "Passive"`,
		`tostring(bag[tostring(fields.["key"]["next"])]) == "Passive"`,
		`tostring(bag[tostring(parse_json(fields).["key"])]) == "Passive"`,
		`tostring(bag[tostring(fields . [ "key" ])]) == "Passive"`,
		"tostring(bag[tostring(fields // fake [ ] .\n .[\"key\"])]) == \"Passive\"",
		"tostring(bag[tostring(fields. // fake [ ] .\n [\"key\"])]) == \"Passive\"",
		"tostring(bag[tostring(fields.[ // fake ] .\n 'key'])]) == \"Passive\"",
		`tostring(bag[tostring(fields.["// [ . key"])]) == "Passive"`,
	} {
		t.Run(predicate, func(t *testing.T) { checkNestedDotIndexSource(t, predicate) })
	}
}

func checkNestedDotIndexSource(t *testing.T, predicate string) {
	t.Helper()
	query := "T | where " + predicate
	if errors := Validate(query); len(errors) != 0 {
		t.Errorf("valid accessor rejected: %v", errors)
	}
	for api, value := range allQueryAPIs(query) {
		t.Run(fmt.Sprint(api), func(t *testing.T) {
			errors, incomplete := queryResultStatus(value)
			if len(errors) != 0 || incomplete {
				t.Fatalf("native status: errors=%v incomplete=%v", errors, incomplete)
			}
			r := legacyParseResult(t, value)
			if !reflect.DeepEqual(r.DataSources, []string{"T"}) || r.ExpressionIncomplete || r.Expression == nil || r.Expression.Operator != BooleanScalar || r.Expression.Scalar == nil || r.Expression.Scalar.Text != predicate {
				t.Fatalf("authored scalar/source lost: %+v", r)
			}
			scalar := r.Expression.Scalar
			if r.Dataflow == nil || len(r.Dataflow.Stages) != 1 {
				t.Fatalf("missing filter stage: %+v", r.Dataflow)
			}
			stage := r.Dataflow.Stages[0]
			if stage.Command != "where" || stage.Source != "where "+predicate || len(stage.Inputs) != 1 || scalar.StageID != stage.ID || scalar.InputScopeID != stage.Inputs[0].ScopeID || scalar.Pipeline != 0 || scalar.PipeStage != 0 {
				t.Fatalf("filter ownership: scalar=%+v stage=%+v", scalar, stage)
			}
		})
	}
}

func TestNestedDotIndexDeclarationExtend(t *testing.T) {
	const declaration = `dynamic({"0":"Normal", "1":"Passive", "4":"EDR Block"})`
	const expression = `tostring(AvModeDescription[tostring(AdditionalFields.["AvMode"])])`
	query := `let AvModeDescription = ` + declaration + `; DeviceTvmInfoGathering | extend AvMode = ` + expression + ` | where AvMode == "Passive"`
	for api, value := range allQueryAPIs(query) {
		t.Run(fmt.Sprint(api), func(t *testing.T) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || !reflect.DeepEqual(r.DataSources, []string{"DeviceTvmInfoGathering"}) || r.Expression == nil || r.ExpressionIncomplete || len(r.Conditions) != 1 || r.Conditions[0].Field != "AvMode" || r.Conditions[0].Value != "Passive" {
				t.Fatalf("declaration/operand roles: %+v", r)
			}
			if r.Dataflow == nil || len(r.Dataflow.Stages) != 2 || r.Dataflow.Stages[0].Command != "extend" || r.Dataflow.Stages[1].Command != "where" {
				t.Fatalf("stage roles: %+v", r.Dataflow)
			}
			found := false
			for _, binding := range r.Dataflow.Bindings {
				if binding.Field == "AvMode" && binding.Expression == expression && binding.StageID == r.Dataflow.Stages[0].ID && len(r.Dataflow.Stages[0].Inputs) == 1 && binding.InputScopeID == r.Dataflow.Stages[0].Inputs[0].ScopeID {
					found = true
				}
			}
			if !found {
				t.Fatalf("authored extend binding lost: %+v", r.Dataflow.Bindings)
			}
		})
	}
}

func TestNestedDotIndexMalformed(t *testing.T) {
	for _, inner := range []string{`fields.[]`, `fields.["key"`, `fields.[i +]`, `fields.[i,j]`, `.["key"]`, `fields..["key"]`, `fields.["key]`, `fields.["key"] +`, `fields.[i +]["key"]`, `fields.["key"][]`, `fields./*[fake]*/["key"]`, `fields[other[i +]]`, `fields[other.["key"]other]`, `fields[other["key"]other]`, `fields[other["key"][]]`, `fields[other[i,j]]`} {
		query := `T | where tostring(bag[tostring(` + inner + `)]) == "Passive"`
		t.Run(inner, func(t *testing.T) {
			if errors := Validate(query); len(errors) == 0 {
				t.Error("malformed accessor validated")
			}
			for _, value := range allQueryAPIs(query) {
				r := legacyParseResult(t, value)
				if len(r.Errors) == 0 || hasRecoveredParserPanic(r.Errors) || r.Expression != nil || r.Dataflow != nil {
					t.Fatalf("malformed accessor published authority: %+v", r)
				}
			}
		})
	}
}

func TestNestedDotIndexBounds(t *testing.T) {
	const query = `T | where tostring(bag[tostring(fields.["key"])]) == "Passive"`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, r := range []*ParseResult{ExtractConditionsContext(ctx, query), ExtractConditionsWithDeclarationsContext(ctx, query)} {
		if len(r.Errors) == 0 || r.Expression != nil || r.Dataflow != nil {
			t.Fatalf("cancellation leaked authority: %+v", r)
		}
	}
	for _, configure := range []func(*parseLimits){func(l *parseLimits) { l.maxWork = 50 }, func(l *parseLimits) { l.maxNestingDepth = 2 }} {
		limits := defaultParseLimits()
		configure(&limits)
		nested := `T | where tostring(bag[` + strings.Repeat(`bag[`, 5) + `tostring(fields.["key"])` + strings.Repeat(`]`, 5) + `]) == "Passive"`
		r := extractConditionsContext(context.Background(), nested, limits)
		if len(r.Errors) == 0 || r.Expression != nil || r.Dataflow != nil {
			t.Fatalf("selector budget leaked authority: %+v", r)
		}
	}
}

// R1 dot-property cases regressed in c509; bracket-only cases expose the same
// preexisting projection boundary. All suffixes lack a required operator.
func TestNestedDotIndexProjectionRejectsAdjacentSuffix(t *testing.T) {
	for _, property := range []string{`fields.["key"]`, `fields["key"]`} {
		for _, suffix := range []string{`other`, `1`, `and`, `tostring(x)`, " // suffix\n other"} {
			inner := property + suffix
			query := `T | where tostring(bag[tostring(` + inner + `)]) == "Passive"`
			t.Run(inner, func(t *testing.T) {
				if errors := Validate(query); len(errors) == 0 {
					t.Error("adjacent suffix validated")
				}
				for api, value := range allQueryAPIs(query) {
					t.Run(fmt.Sprint(api), func(t *testing.T) {
						errors, _ := queryResultStatus(value)
						r := legacyParseResult(t, value)
						if len(errors) == 0 || len(r.Errors) == 0 || hasRecoveredParserPanic(r.Errors) || r.Expression != nil || r.Dataflow != nil {
							t.Fatalf("malformed suffix published authority: %+v", r)
						}
					})
				}
			})
		}
	}
}

func TestNestedDotIndexProjectionPreservesLegalContinuation(t *testing.T) {
	for _, property := range []string{`fields.["key"]`, `fields["key"]`} {
		for _, suffix := range []string{`+1`, `=="value"`, `.next`, `[0]`, " // legal [fake] .\n +1"} {
			predicate := `tostring(bag[tostring(` + property + suffix + `)]) == "Passive"`
			t.Run(property+suffix, func(t *testing.T) { checkNestedDotIndexSource(t, predicate) })
		}
	}
}

func TestNestedDotIndexProjectionIntervalShapes(t *testing.T) {
	for _, predicate := range []string{
		`tostring(bag[tostring(fields[other["key"]])]) == "Passive"`,
		`tostring(bag[tostring(fields[other.["key"]])]) == "Passive"`,
		`tostring(bag[tostring(fields[other[indices[0]]])]) == "Passive"`,
		`tostring(bag[tostring(fields[other["key"]][0])]) == "Passive"`,
		`tostring(bag[strcat(tostring(fields["key"]), tostring(other["next"]))]) == "Passive"`,
	} {
		t.Run(predicate, func(t *testing.T) { checkNestedDotIndexSource(t, predicate) })
	}
}
