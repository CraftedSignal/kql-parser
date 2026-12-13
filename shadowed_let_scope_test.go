package kql

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func TestPortablePredicatesUseVisibleShadowedLetBinding(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantFields []string
		wantPipes  []int
		incomplete bool
		candidate  bool
	}{
		{
			name:       "later plain binding shadows filtered binding",
			query:      `let A=T|where X==1; let A=U; union A,B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "later filtered binding is visible",
			query:      `let A=U; let A=T|where X==1; union A,B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "case distinct names remain distinct",
			query:      `let A=T|where X==1; let a=U|where Y==2; union A,B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "quoted duplicate name is shadowed",
			query:      `let ['A']=T|where X==1; let ["A"]=U; union ['A'],B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "dependency binds before later redefinition",
			query:      `let A=T|where X==1; let B=A|where Y==2; let A=U; B`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "dependency binds after redefinition",
			query:      `let A=T|where X==1; let A=U; let B=A|where Y==2; B`,
			wantFields: []string{"Y"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "transitive dependency keeps definition-time binding",
			query:      `let A=T|where X==1; let B=A|where Y==2; let A=U; let C=B|where Z==3; C`,
			wantFields: []string{"X", "Y", "Z"},
			wantPipes:  []int{-1, -1, -1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "forward dependency fails closed without later candidate leakage",
			query:      `let B=A|where Y==2; let A=T|where X==1; B`,
			wantFields: []string{"Y"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "used union body follows referenced tabular let",
			query:      `let D=T|where X==1; let A=union (D), U; A`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "union dependency uses visible shadowed binding",
			query:      `let D=T|where X==1; let D=U; let A=union (D), V; A`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "union body filter remains an incomplete candidate",
			query:      `let A=union (T|where X==1), U; A`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
			incomplete: true,
			candidate:  true,
		},
		{
			name:       "unused unsupported union body stays out",
			query:      `let D=T|where X==1; let A=union (D), U; B`,
			wantFields: []string{},
			wantPipes:  []int{},
		},
		{
			name:       "unused shadowed declaration stays out",
			query:      `let A=T|where X==1; let A=U; B|where Z==3`,
			wantFields: []string{"Z"},
			wantPipes:  []int{0},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if owners, ok := shadowedOwnedExpectations(test.name); ok {
				for _, value := range []any{parsed, AnalyzeQuery(test.query)} {
					assertShadowedOwnedBindings(t, value, owners, test.incomplete, test.name == "later filtered binding is visible" || test.name == "case distinct names remain distinct")
					if test.name == "forward dependency fails closed without later candidate leakage" {
						root := legacyParseResult(t, value)
						body := legacyOwnedBody(t, value, "B")
						if !reflect.DeepEqual(root.DataSources, []string{"T", "A"}) || !reflect.DeepEqual(body.DataSources, []string{"A"}) || len(body.Pipelines) != 1 || body.Pipelines[0].Source != "A" || len(body.Dataflow.Scopes) != 2 || body.Dataflow.Scopes[0].Mode != "input" || body.Dataflow.Scopes[0].Source != "A" {
							t.Fatalf("forward physical A was rebound or dropped: root=%+v body=%+v", root, body)
						}
					}
				}
				return
			}
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("ExtractConditions fields = %q, want %q; errors=%v", got, test.wantFields, parsed.Errors)
			}
			if got := conditionPipelines(parsed.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("ExtractConditions pipelines = %v, want %v", got, test.wantPipes)
			}
			if parsed.ExpressionIncomplete != test.incomplete {
				t.Fatalf("ExtractConditions incomplete = %t, want %t; errors=%v", parsed.ExpressionIncomplete, test.incomplete, parsed.Errors)
			}
			if hasUnownedLetCandidate(parsed.Conditions) != test.candidate {
				t.Fatalf("ExtractConditions unowned let candidates = %t, want %t: %+v", hasUnownedLetCandidate(parsed.Conditions), test.candidate, parsed.Conditions)
			}
			if test.incomplete && !containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("missing let ownership diagnostic: %v", parsed.Errors)
			}
			if !test.incomplete && containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("shadowed or unused let leaked an ownership diagnostic: %v", parsed.Errors)
			}

			semantic := AnalyzeQuery(test.query)
			if got := conditionFields(semantic.Conditions); !reflect.DeepEqual(got, test.wantFields) || semantic.ExpressionIncomplete != test.incomplete {
				t.Fatalf("AnalyzeQuery fields=%q incomplete=%t, want fields=%q incomplete=%t; errors=%v", got, semantic.ExpressionIncomplete, test.wantFields, test.incomplete, semantic.Errors)
			}
			if test.incomplete && (semantic.Expression != nil || len(test.wantFields) > 0 && len(semantic.ExpressionFragments) == 0) {
				t.Fatalf("AnalyzeQuery did not retain incomplete fragments: %+v", semantic)
			}
			encoded, err := json.Marshal(semantic)
			if err != nil {
				t.Fatal(err)
			}
			var restored SemanticQuery
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored.ExpressionIncomplete != test.incomplete || !reflect.DeepEqual(conditionFields(restored.Conditions), test.wantFields) {
				t.Fatalf("JSON lost shadow-resolution result: %+v", restored)
			}
		})
	}
}

func TestShadowedLetResolutionUsesSharedBudgetAndCancellation(t *testing.T) {
	query := `let A=T|where X==1; let B=A|where Y==2; let A=U; union B,C`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := ExtractConditionsContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled extraction returned partial output: %+v", result)
	}
	if result := AnalyzeQueryContext(ctx, query); len(result.Errors) == 0 || len(result.Conditions) != 0 {
		t.Fatalf("canceled analysis returned partial output: %+v", result)
	}

	limits := defaultParseLimits()
	limits.maxWork = 100
	if result := extractConditionsContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited extraction returned partial output: %+v", result)
	}
	if result := analyzeQueryContext(context.Background(), query, limits); !containsString(result.Errors, "parser limit exceeded: work budget") || len(result.Conditions) != 0 {
		t.Fatalf("work-limited analysis returned partial output: %+v", result)
	}
}

func hasUnownedLetCandidate(conditions []Condition) bool {
	for _, condition := range conditions {
		if condition.Pipeline == -1 {
			return true
		}
	}
	return false
}

type shadowedOwnedExpectation struct {
	name, expression, field, value string
	pipeline                       int
	incomplete, complete           bool
	target                         int // -1 has no imported binding result
}

func shadowedOwnedExpectations(name string) ([]shadowedOwnedExpectation, bool) {
	switch name {
	case "later filtered binding is visible":
		return []shadowedOwnedExpectation{{"A", "T|where X==1", "X", "1", 0, false, true, -1}}, true
	case "case distinct names remain distinct":
		return []shadowedOwnedExpectation{{"A", "T|where X==1", "X", "1", 0, false, true, -1}}, true
	case "dependency binds before later redefinition":
		return []shadowedOwnedExpectation{{"B", "A|where Y==2", "Y", "2", 0, true, true, 1}, {"A", "T|where X==1", "X", "1", 0, false, true, -1}}, true
	case "dependency binds after redefinition":
		return []shadowedOwnedExpectation{{"B", "A|where Y==2", "Y", "2", 0, false, true, 1}, {"A", "U", "", "", 0, false, true, -1}}, true
	case "transitive dependency keeps definition-time binding":
		return []shadowedOwnedExpectation{{"C", "B|where Z==3", "Z", "3", 0, true, true, 1}, {"B", "A|where Y==2", "Y", "2", 0, true, true, 2}, {"A", "T|where X==1", "X", "1", 0, false, true, -1}}, true
	case "forward dependency fails closed without later candidate leakage":
		return []shadowedOwnedExpectation{{"B", "A|where Y==2", "Y", "2", 0, false, true, -1}}, true
	case "used union body follows referenced tabular let":
		return []shadowedOwnedExpectation{{"A", "union (D), U", "", "", 0, true, false, 1}, {"D", "T|where X==1", "X", "1", 0, false, true, -1}}, true
	case "union dependency uses visible shadowed binding":
		return []shadowedOwnedExpectation{{"A", "union (D), V", "", "", 0, false, false, 1}, {"D", "U", "", "", 0, false, true, -1}}, true
	case "union body filter remains an incomplete candidate":
		return []shadowedOwnedExpectation{{"A", "union (T|where X==1), U", "X", "1", 1, true, false, -1}}, true
	}
	return nil, false
}

func assertShadowedOwnedBindings(t *testing.T, value any, want []shadowedOwnedExpectation, incomplete, opaqueRoot bool) {
	t.Helper()
	root := legacyParseResult(t, value)
	if root.BindingGraph == nil || len(root.BindingGraph.Invocations) != len(want) || len(root.Errors) != 0 || len(root.Conditions) != 0 || root.Expression != nil || root.ExpressionIncomplete != incomplete || len(root.ExpressionFragments) != 0 {
		t.Fatalf("root lost authored scoped ownership: %+v", root)
	}
	if incomplete && !containsString(root.Warnings, legacyScopedBindingNote) {
		t.Fatalf("root missing scoped binding warning: %v", root.Warnings)
	}
	complete := true
	for i, expected := range want {
		call := root.BindingGraph.Invocations[i]
		var declaration *BindingDeclaration
		for n := range root.BindingGraph.Declarations {
			d := &root.BindingGraph.Declarations[n]
			if d.ID == call.DeclarationID {
				declaration = d
			}
		}
		if declaration == nil || declaration.Name != expected.name || declaration.Expression != expected.expression || call.Kind != "let" || call.Complete != expected.complete || call.Body == nil || call.Body.BindingGraph != nil {
			t.Fatalf("owner %d resolved wrong authored declaration: call=%+v declaration=%+v want=%+v", i, call, declaration, expected)
		}
		if i == 0 && call.ParentID != "" || i > 0 && call.ParentID != root.BindingGraph.Invocations[i-1].ID {
			t.Fatalf("owner %d lost evaluation ancestry: %+v", i, call)
		}
		body := call.Body
		if len(body.Errors) != 0 || body.Dataflow == nil || body.Dataflow.Complete != expected.complete || body.ExpressionIncomplete != expected.incomplete {
			t.Fatalf("owner %d lost flow/Boolean certainty: %+v", i, body)
		}
		if !expected.complete {
			complete = false
			found := false
			for _, d := range body.Dataflow.Diagnostics {
				if d.Code == "unsupported_stage_dataflow" && d.Message == "unrepresented union output" {
					found = true
				}
			}
			if !found {
				t.Fatalf("owner %d missing exact opaque union reason: %+v", i, body.Dataflow)
			}
		}
		if expected.field == "" {
			if len(body.Conditions) != 0 {
				t.Fatalf("unexpected owner %d predicates: %+v", i, body.Conditions)
			}
		} else {
			if len(body.Conditions) != 1 {
				t.Fatalf("owner %d predicate count: %+v", i, body.Conditions)
			}
			c := body.Conditions[0]
			if c.Field != expected.field || c.Operator != "==" || c.Value != expected.value || c.RHS == nil || c.RHS.Kind != OperandNumber || c.Pipeline != expected.pipeline || c.StageID == "" || c.InputScopeID == "" || c.FieldBinding == nil {
				t.Fatalf("owner %d predicate changed: %+v", i, c)
			}
			if expected.incomplete {
				if body.Expression != nil || len(body.ExpressionFragments) != 1 {
					t.Fatalf("owner %d lost scoped fragment: %+v", i, body)
				}
			} else if body.Expression == nil || len(body.ExpressionFragments) != 0 {
				t.Fatalf("owner %d lost complete local predicate: %+v", i, body)
			}
		}
		targets := 0
		for _, scope := range body.Dataflow.Scopes {
			if scope.Target != nil {
				targets++
				if expected.target < 0 {
					t.Fatalf("owner %d acquired later declaration: %+v", i, scope)
				}
				target := root.BindingGraph.Invocations[expected.target]
				path := fmt.Sprintf("/binding_graph/invocations/%d/body", expected.target)
				if scope.Mode != "reference" || scope.InvocationID != target.ID || scope.Target.QueryPath != path || scope.Target.ScopeID != target.Body.Dataflow.OutputScopeID {
					t.Fatalf("owner %d definition-time target changed: %+v", i, scope)
				}
			}
		}
		if expected.target >= 0 && targets != 1 {
			t.Fatalf("owner %d expected one imported definition-time result, got %d", i, targets)
		}
	}
	if root.BindingGraph.Complete != complete || root.Dataflow == nil || root.Dataflow.Complete != (complete && !opaqueRoot) {
		t.Fatalf("root did not propagate exact owner completeness: %+v", root)
	}
	if opaqueRoot {
		found := false
		for _, d := range root.Dataflow.Diagnostics {
			found = found || d.Code == "unsupported_stage_dataflow" && d.Message == "unrepresented union output"
		}
		if !found {
			t.Fatalf("root lost opaque union diagnostic: %+v", root.Dataflow)
		}
	}
	// Verify the same exact owner/declaration graph survives the public JSON shape.
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var restored ParseResult
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(root.BindingGraph, restored.BindingGraph) || !reflect.DeepEqual(root.ExpressionFragments, restored.ExpressionFragments) {
		t.Fatal("JSON lost shadowed binding ownership")
	}
}
