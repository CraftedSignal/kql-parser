package kql

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
)

// These public-path facts come from Microsoft's reduce syntax and the
// independently frozen reduce-source-roles-v1 audit. Replacing reduce with a
// filter, retaining its input schema, or leaking its options must fail here.
func TestReduceOperatorPublicRoles(t *testing.T) {
	public, err := os.ReadFile("testdata/reduce_operator_public.kql")
	if err != nil {
		t.Fatal(err)
	}
	type filter struct {
		field, operator, value string
		stage                  int
		kind                   OperandKind
	}
	for _, tc := range []struct {
		name, query, source, stageSource string
		stage                            int
		filters                          []filter
	}{
		{"public", string(public), "AppServiceHTTPLogs", `reduce by strcat(CsMethod, ':\\', CsUriStem)`, 1, []filter{{"ScStatus", ">=", "500", 0, OperandNumber}}},
		{"minimal", `AppServiceHTTPLogs | where ScStatus >= 500 | reduce by strcat(CsMethod, ':\\', CsUriStem)`, "AppServiceHTTPLogs", `reduce by strcat(CsMethod, ':\\', CsUriStem)`, 1, []filter{{"ScStatus", ">=", "500", 0, OperandNumber}}},
		{"threshold", `T | where A == 1 | reduce by S with threshold=0.1`, "T", `reduce by S with threshold=0.1`, 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"characters", `T | where A == 1 | reduce by S with characters="_|"`, "T", `reduce by S with characters="_|"`, 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"both options", `T | where A == 1 | reduce by S with threshold=0.1, characters="_-"`, "T", `reduce by S with threshold=0.1, characters="_-"`, 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"source kind", `T | where A == 1 | reduce kind=source by S`, "T", `reduce kind=source by S`, 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"scalar comparison", `T | where A == 1 | reduce by tostring(B == 2)`, "T", `reduce by tostring(B == 2)`, 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"authored trivia", "T | where A == 1 | // λ | reduce by Fake\n reduce kind = source by strcat(S, ' | reduce by Fake')\n with threshold = 0.1, characters = '|_'", "T", "// λ | reduce by Fake\n reduce kind = source by strcat(S, ' | reduce by Fake')\n with threshold = 0.1, characters = '|_'", 1, []filter{{"A", "==", "1", 0, OperandNumber}}},
		{"closed input and later filter", `T | project A=src, S=text | where A == 1 | reduce by S | where Pattern == "x"`, "T", `reduce by S`, 2, []filter{{"A", "==", "1", 1, OperandNumber}, {"Pattern", "==", "x", 3, OperandString}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for api, result := range allQueryAPIs(tc.query) {
				t.Run(fmt.Sprint(api), func(t *testing.T) {
					check := func(value any) {
						r := legacyParseResult(t, value)
						if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Expression == nil || !reflect.DeepEqual(r.DataSources, []string{tc.source}) {
							t.Fatalf("syntax/filter/source: errors=%v incomplete=%v expression=%+v sources=%v", r.Errors, r.ExpressionIncomplete, r.Expression, r.DataSources)
						}
						if len(r.Conditions) != len(tc.filters) {
							t.Fatalf("extra or missing filters: %+v", r.Conditions)
						}
						for i, want := range tc.filters {
							c := r.Conditions[i]
							if c.Field != want.field || c.Operator != want.operator || c.Negated || c.Pipeline != 0 || c.PipeStage != want.stage || c.RHS == nil || c.RHS.Kind != want.kind || c.RHS.Value != want.value {
								t.Fatalf("filter %d: %+v; want %+v", i, c, want)
							}
						}
						// Check the returned Boolean tree as well as the flat view:
						// dropping/reordering a filter cannot pass through counts.
						switch typed := value.(type) {
						case *ParseResult:
							want := &ConditionExpression{Operator: BooleanCondition, ConditionIndex: 0}
							if len(tc.filters) == 2 {
								want = &ConditionExpression{Operator: BooleanAnd, Children: []*ConditionExpression{{Operator: BooleanCondition, ConditionIndex: 0}, {Operator: BooleanCondition, ConditionIndex: 1}}}
							}
							if !reflect.DeepEqual(typed.Expression, want) {
								t.Fatalf("filter expression: got %+v want %+v", typed.Expression, want)
							}
						case *SemanticQuery:
							leaves := []*SemanticExpression{typed.Expression}
							if len(tc.filters) == 2 {
								if typed.Expression.Operator != BooleanAnd || typed.Expression.Condition != nil {
									t.Fatal("neighbor filters lost AND composition")
								}
								leaves = typed.Expression.Children
							}
							if len(leaves) != len(tc.filters) {
								t.Fatal("semantic filter leaves missing")
							}
							for i, leaf := range leaves {
								if leaf == nil || leaf.Operator != BooleanCondition || len(leaf.Children) != 0 || !reflect.DeepEqual(leaf.Condition, &typed.Conditions[i]) {
									t.Fatalf("semantic filter leaf %d lost verified condition: %+v", i, leaf)
								}
							}
						}
						flow := r.Dataflow
						if flow == nil || flow.Complete {
							t.Fatalf("reduce output must remain incomplete: %+v", flow)
						}
						var stage *DataflowStage
						for i := range flow.Stages {
							if flow.Stages[i].PipeStage == tc.stage && flow.Stages[i].Pipeline == 0 {
								if stage != nil {
									t.Fatal("duplicate reduction stage")
								}
								stage = &flow.Stages[i]
							}
						}
						if stage == nil || stage.Command != "reduce" || stage.Source != tc.stageSource || stage.Effect != "opaque" || len(stage.Inputs) != 1 || len(stage.BindingIDs) != 0 {
							t.Fatalf("authored opaque reduction: %+v", stage)
						}
						for _, prior := range flow.Stages {
							if prior.Pipeline == 0 && prior.PipeStage == tc.stage-1 && prior.OutputScopeID != stage.Inputs[0].ScopeID {
								t.Fatal("reduction lost actual upstream scope")
							}
						}
						found := false
						for _, scope := range flow.Scopes {
							if scope.ID == stage.OutputScopeID {
								found = true
								if scope.Mode != "opaque" || len(scope.BindingIDs) != 0 {
									t.Fatalf("invented output schema: %+v", scope)
								}
							}
						}
						if !found {
							t.Fatal("missing reduction output scope")
						}
						for _, b := range flow.Bindings {
							if b.StageID == stage.ID {
								t.Fatalf("invented reduction binding: %+v", b)
							}
						}
					}
					check(result)
					// Independently decode the actual public JSON shape for each API.
					raw, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					switch result.(type) {
					case *ParseResult:
						var decoded ParseResult
						if err = json.Unmarshal(raw, &decoded); err != nil {
							t.Fatal(err)
						}
						check(&decoded)
					case *SemanticQuery:
						var decoded SemanticQuery
						if err = json.Unmarshal(raw, &decoded); err != nil {
							t.Fatal(err)
						}
						check(&decoded)
					}
				})
			}
		})
	}
}

func TestReduceOperatorIdentifierAndLiteralControls(t *testing.T) {
	for _, query := range []string{`reduce | where reduce == 1`, `T | where S == "| reduce by Fake with threshold=1"`} {
		for _, result := range allQueryAPIs(query) {
			r := legacyParseResult(t, result)
			if len(r.Errors) != 0 || r.ExpressionIncomplete || len(r.Conditions) != 1 || r.Dataflow == nil || !r.Dataflow.Complete {
				t.Fatalf("%s: %+v", query, r)
			}
			for _, stage := range r.Dataflow.Stages {
				if stage.Command == "reduce" {
					t.Fatalf("identifier/literal became reduction: %+v", stage)
				}
			}
		}
	}
}

func TestReduceOperatorMalformedHeaders(t *testing.T) {
	for _, query := range []string{`T | reduce by`, `T | reduce S`, `T | reduce kind=source S`, `T | reduce by S with threshold=`, `T | reduce by S with characters=`} {
		for _, result := range allQueryAPIs(query) {
			if r := legacyParseResult(t, result); len(r.Errors) == 0 {
				t.Fatalf("malformed reduction accepted: %s", query)
			}
		}
	}
}

// A contextual operator must not bypass IDENTIFIER-only declaration, binding,
// or selector roles. These expectations precede the lexical-role repair.
func TestReduceContextualIdentifierRoles(t *testing.T) {
	t.Run("unresolved parameter", func(t *testing.T) {
		for _, value := range allQueryAPIs(`declare query_parameters(reduce:string); T | where S == reduce`) {
			r := legacyParseResult(t, value)
			if len(r.Errors) == 0 || !r.ExpressionIncomplete || r.Expression != nil || len(r.Conditions) != 0 || !reflect.DeepEqual(r.DataSources, []string{"T"}) {
				t.Fatalf("unresolved reduce parameter became a field predicate: %+v", r)
			}
		}
	})
	for _, tc := range []struct {
		name, query, rootField, rootValue string
		bodies                            map[string]string
		scalar                            bool
	}{
		{"let", `let reduce = T | where A == 1; reduce | where B == 2`, "B", "2", map[string]string{"reduce": "A"}, false},
		{"let chain", `let reduce = T | where A == 1; let V = reduce | where B == 2; V | where C == 3`, "C", "3", map[string]string{"reduce": "A", "V": "B"}, false},
		{"scalar formal function", `let reduce = (x:string) { T | where S == x }; reduce("ok")`, "", "", map[string]string{"reduce": "S == x"}, true},
		{"invoked function", `let reduce = (t:(A:long)) { t | where A == 1 }; T | invoke reduce()`, "", "", map[string]string{"reduce": "A"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range allQueryAPIs(tc.query) {
				r := legacyParseResult(t, value)
				if len(r.Errors) != 0 || !reflect.DeepEqual(r.DataSources, []string{"T"}) || r.BindingGraph == nil || len(r.BindingGraph.Invocations) != len(tc.bodies) || r.Expression != nil || !r.ExpressionIncomplete {
					t.Fatalf("reduce invocation/source ownership lost: %+v", r)
				}
				wantRoots := 0
				if tc.rootField != "" {
					wantRoots = 1
				}
				if len(r.Conditions) != wantRoots {
					t.Fatalf("body filter leaked into root: %+v", r.Conditions)
				}
				if wantRoots == 1 {
					c := r.Conditions[0]
					if c.Field != tc.rootField || c.Operator != "==" || c.RHS == nil || c.RHS.Kind != OperandNumber || c.RHS.Value != tc.rootValue || c.Pipeline != 0 || c.PipeStage != 0 {
						t.Fatalf("root filter lost: %+v", c)
					}
				}
				for name, field := range tc.bodies {
					body := legacyOwnedBody(t, value, name)
					expression := body.Expression
					if name == "V" {
						// V owns B locally; the earlier reduce body's A remains
						// separately owned, so their composite is withheld.
						if body.Expression != nil || !body.ExpressionIncomplete || len(body.ExpressionFragments) != 1 {
							t.Fatalf("nested invocation filter ownership lost: %+v", body)
						}
						expression = body.ExpressionFragments[0]
					} else if body.ExpressionIncomplete {
						t.Fatalf("independent body filter became incomplete: %+v", body)
					}
					if len(body.Errors) != 0 || expression == nil {
						t.Fatalf("owned body filter lost: %+v", body)
					}
					if tc.scalar {
						if len(body.Conditions) != 0 || body.Expression.Operator != BooleanScalar || body.Expression.Scalar == nil || body.Expression.Scalar.Text != field || body.Expression.Scalar.EnvironmentID == "" {
							t.Fatalf("formal comparison must stay an owned scalar: %+v", body)
						}
						continue
					}
					wantValue := "1"
					if name == "V" {
						wantValue = "2"
					}
					if len(body.Conditions) != 1 || body.Conditions[0].Field != field || body.Conditions[0].Operator != "==" || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Kind != OperandNumber || body.Conditions[0].RHS.Value != wantValue || body.Conditions[0].Pipeline != 0 || body.Conditions[0].PipeStage != 0 || expression.Operator != BooleanCondition || expression.ConditionIndex != 0 {
						t.Fatalf("independent body filter changed: %+v", body)
					}
				}
			}
		})
	}
	t.Run("spaced selector", func(t *testing.T) {
		for _, value := range allQueryAPIs(`T | where tostring(reduce ["x"]) == "ok"`) {
			r := legacyParseResult(t, value)
			if len(r.Errors) != 0 || r.ExpressionIncomplete || r.Expression == nil || !reflect.DeepEqual(r.DataSources, []string{"T"}) || len(r.Conditions) != 0 || r.Expression.Operator != BooleanScalar || r.Expression.Scalar == nil || r.Expression.Scalar.Text != `tostring(reduce ["x"]) == "ok"` || r.Expression.Scalar.Pipeline != 0 || r.Expression.Scalar.PipeStage != 0 {
				t.Fatalf("valid spaced reduce selector rejected: %+v", r)
			}
		}
	})
}
