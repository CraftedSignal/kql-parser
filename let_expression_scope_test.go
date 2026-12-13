package kql

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestReachableLetFiltersMakeRootExpressionIncomplete(t *testing.T) {
	tests := []struct {
		name       string
		query      string
		wantFields []string
		wantPipes  []int
	}{
		{
			name:       "union alias only",
			query:      `let A = T | where X == 1; union A, B`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "union alias with downstream filter",
			query:      `let A = T | where X == 1; union A, B | where Z == 2`,
			wantFields: []string{"Z", "X"},
			wantPipes:  []int{0, -1},
		},
		{
			name:       "join alias with downstream filter",
			query:      `let A = T | where X == 1; B | where Z == 2 | join (A) on K`,
			wantFields: []string{"Z", "X"},
			wantPipes:  []int{0, -1},
		},
		{
			name:       "lookup alias",
			query:      `let A = T | where X == 1; B | lookup (A) on K`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "transitive let through nested union",
			query:      `let A = T | where X == 1; let C = A | where Y == 2; union C, B | where Z == 3`,
			wantFields: []string{"Z", "X", "Y"},
			wantPipes:  []int{0, -1, -1},
		},
		{
			name:       "union branches inside reachable let",
			query:      `let A = union (T | where X == 1), (U | where Y == 2); A`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
		},
		{
			name:       "materialize source alias",
			query:      `let A = materialize(T | where X == 1); union A, U`,
			wantFields: []string{"X"},
			wantPipes:  []int{-1},
		},
		{
			name:       "untranslatable reachable filter",
			query:      `let A = T | where tostring(X) != ""; union A, U | where Z == 3`,
			wantFields: []string{"Z"},
			wantPipes:  []int{0},
		},
		{
			name:       "transitive materialize alias",
			query:      `let A = materialize(T | where X == 1); let C = A | where Y == 2; union C, U`,
			wantFields: []string{"X", "Y"},
			wantPipes:  []int{-1, -1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			parsed := ExtractConditions(test.query)
			if test.name == "union alias only" || test.name == "union alias with downstream filter" || test.name == "transitive let through nested union" || test.name == "materialize source alias" || test.name == "untranslatable reachable filter" || test.name == "transitive materialize alias" {
				for _, value := range []any{parsed, AnalyzeQuery(test.query)} {
					root := legacyParseResult(t, value)
					if root.Expression != nil || !root.ExpressionIncomplete || root.BindingGraph == nil || root.Dataflow == nil || root.Dataflow.Complete || len(root.Errors) != 0 {
						t.Fatalf("root lost union uncertainty or ownership: %+v", root)
					}
					wantRoot := []string{}
					if test.name == "union alias with downstream filter" || test.name == "transitive let through nested union" || test.name == "untranslatable reachable filter" {
						wantRoot = []string{"Z"}
					}
					if !reflect.DeepEqual(conditionFields(root.Conditions), wantRoot) {
						t.Fatalf("root fields=%v want=%v", conditionFields(root.Conditions), wantRoot)
					}
					body := legacyOwnedBody(t, value, "A")
					if test.name == "untranslatable reachable filter" {
						if len(body.Conditions) != 0 || body.Expression == nil || len(scalarLeaves(body.Expression)) != 1 {
							t.Fatalf("scalar body filter lost: %+v", body)
						}
					} else {
						if len(body.Conditions) != 1 || body.Conditions[0].Field != "X" || body.Conditions[0].Operator != "==" || body.Conditions[0].Value != "1" || body.Conditions[0].RHS == nil || body.Conditions[0].RHS.Kind != OperandNumber || body.Conditions[0].StageID == "" || body.Conditions[0].FieldBinding == nil || body.Expression == nil {
							t.Fatalf("owned X filter lost: %+v", body)
						}
					}
					if test.name == "transitive let through nested union" || test.name == "transitive materialize alias" {
						outer := legacyOwnedBody(t, value, "C")
						if len(outer.Conditions) != 1 || outer.Conditions[0].Field != "Y" || outer.Conditions[0].Operator != "==" || outer.Conditions[0].Value != "2" || outer.Conditions[0].RHS == nil || outer.Conditions[0].RHS.Kind != OperandNumber || outer.Conditions[0].StageID == "" || outer.Conditions[0].FieldBinding == nil || outer.Expression != nil || !outer.ExpressionIncomplete || len(outer.ExpressionFragments) != 1 {
							t.Fatalf("owned Y filter lost: %+v", outer)
						}
					}
				}
				return
			}
			if test.name == "join alias with downstream filter" || test.name == "lookup alias" || test.name == "union branches inside reachable let" {
				for _, value := range []any{parsed, AnalyzeQuery(test.query)} {
					root := legacyParseResult(t, value)
					body := legacyOwnedBody(t, value, "A")
					if root.Expression != nil || !root.ExpressionIncomplete || !containsString(root.Warnings, legacyScopedBindingNote) || len(root.Errors) != 0 {
						t.Fatalf("root lost scoped ownership: %+v", root)
					}
					wantRoot := []string{}
					if test.name == "join alias with downstream filter" {
						wantRoot = []string{"Z"}
					}
					if !reflect.DeepEqual(conditionFields(root.Conditions), wantRoot) {
						t.Fatalf("root fields=%v want=%v", conditionFields(root.Conditions), wantRoot)
					}
					wantBody := []string{"X"}
					if test.name == "union branches inside reachable let" {
						wantBody = []string{"X", "Y"}
					}
					if !reflect.DeepEqual(conditionFields(body.Conditions), wantBody) {
						t.Fatalf("body fields=%v want=%v", conditionFields(body.Conditions), wantBody)
					}
					for i, c := range body.Conditions {
						wantPipeline, wantPipeStage := 0, 0
						if test.name == "union branches inside reachable let" {
							wantPipeline = i + 1
							wantPipeStage = i
						}
						if c.Pipeline != wantPipeline || c.PipeStage != wantPipeStage || c.RHS == nil || c.RHS.Kind != OperandNumber || c.StageID == "" || c.InputScopeID == "" || c.FieldBinding == nil || c.FieldBinding.ScopeID != c.InputScopeID {
							t.Fatalf("body predicate provenance/type changed: %+v", c)
						}
						var nativeStage *DataflowStage
						if body.Dataflow != nil {
							for n := range body.Dataflow.Stages {
								stage := &body.Dataflow.Stages[n]
								if stage.ID == c.StageID {
									nativeStage = stage
								}
							}
						}
						if nativeStage == nil || nativeStage.Command != "where" || nativeStage.Pipeline != wantPipeline || nativeStage.PipeStage != wantPipeStage || len(nativeStage.Inputs) != 1 || nativeStage.Inputs[0].ScopeID != c.InputScopeID {
							t.Fatalf("body predicate lost native authored stage: condition=%+v stage=%+v", c, nativeStage)
						}
						foundInput := false
						for _, scope := range body.Dataflow.Scopes {
							if scope.ID == c.InputScopeID && scope.Pipeline == wantPipeline {
								foundInput = true
							}
						}
						if !foundInput {
							t.Fatalf("body predicate read scope crossed pipelines: %+v", c)
						}
					}

					for i, c := range body.Conditions {
						wantValue := "1"
						if i == 1 {
							wantValue = "2"
						}
						if c.Operator != "==" || c.Value != wantValue {
							t.Fatalf("body predicate changed: %+v", c)
						}
					}
					if len(root.Conditions) > 0 && len(root.ExpressionFragments) == 0 {
						t.Fatal("root fragments lost")
					}
					if body.Expression == nil && len(body.ExpressionFragments) == 0 {
						t.Fatal("body Boolean expression lost")
					}
				}
				return
			}
			if parsed.Expression != nil || !parsed.ExpressionIncomplete {
				t.Fatalf("ExtractConditions must mark the combined expression incomplete and publish no complete expression: %+v", parsed)
			}
			if !containsString(parsed.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("missing let scope diagnostic: %v", parsed.Errors)
			}
			if got := conditionFields(parsed.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("ExtractConditions fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(parsed.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("ExtractConditions pipelines = %v, want %v", got, test.wantPipes)
			}
			if len(parsed.ExpressionFragments) == 0 {
				t.Fatalf("ExtractConditions should retain filter fragments: %+v", parsed)
			}
			parsedIndexes := make(map[int]bool)
			for _, fragment := range parsed.ExpressionFragments {
				for index := range referencedConditionIndexes(fragment) {
					parsedIndexes[index] = true
				}
			}
			for index := range parsed.Conditions {
				if !parsedIndexes[index] {
					t.Fatalf("ExtractConditions fragments dropped condition %d: %+v", index, parsed.ExpressionFragments)
				}
			}

			semantic := AnalyzeQuery(test.query)
			if semantic.Expression != nil || !semantic.ExpressionIncomplete || !containsString(semantic.Errors, portableLetPredicateScopeNote) {
				t.Fatalf("AnalyzeQuery must mark the combined expression incomplete: %+v", semantic)
			}
			if got := conditionFields(semantic.Conditions); !reflect.DeepEqual(got, test.wantFields) {
				t.Fatalf("AnalyzeQuery fields = %q, want %q", got, test.wantFields)
			}
			if got := conditionPipelines(semantic.Conditions); !reflect.DeepEqual(got, test.wantPipes) {
				t.Fatalf("AnalyzeQuery pipelines = %v, want %v", got, test.wantPipes)
			}
			if len(semantic.ExpressionFragments) == 0 {
				t.Fatalf("AnalyzeQuery should retain filter fragments: %+v", semantic)
			}
			semanticFields := make(map[string]bool)
			for _, fragment := range semantic.ExpressionFragments {
				for field := range semanticExpressionFields(fragment) {
					semanticFields[field] = true
				}
			}
			for _, field := range test.wantFields {
				if !semanticFields[field] {
					t.Fatalf("AnalyzeQuery fragments dropped condition %q: %+v", field, semantic.ExpressionFragments)
				}
			}
			encoded, err := json.Marshal(semantic)
			if err != nil {
				t.Fatal(err)
			}
			var restored SemanticQuery
			if err := json.Unmarshal(encoded, &restored); err != nil {
				t.Fatal(err)
			}
			if restored.Expression != nil || !restored.ExpressionIncomplete || len(restored.ExpressionFragments) == 0 {
				t.Fatalf("JSON lost expression uncertainty or fragments: %+v", restored)
			}
		})
	}
}

func TestUnusedLetAndOrdinaryRootExpressionRemainComplete(t *testing.T) {
	for _, query := range []string{
		`let A = T | where X == 1; B | where Z == 2`,
		`let A = union (T | where X == 1), U; B | where Z == 2`,
		`B | where Z == 2`,
	} {
		t.Run(query, func(t *testing.T) {
			for api, parsed := range map[string]*ParseResult{"extract": ExtractConditions(query)} {
				if parsed.Expression == nil || parsed.ExpressionIncomplete || len(parsed.ExpressionFragments) != 0 {
					t.Fatalf("%s expression should remain complete: %+v", api, parsed)
				}
			}
			semantic := AnalyzeQuery(query)
			if semantic.Expression == nil || semantic.ExpressionIncomplete || len(semantic.ExpressionFragments) != 0 {
				t.Fatalf("semantic expression should remain complete: %+v", semantic)
			}
		})
	}
}

func TestLetExpressionIncompleteHonorsBudgetAndCancellation(t *testing.T) {
	query := `let A = T | where X == 1; union A, B | where Z == 2`
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ExtractConditionsContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled extraction returned partial output: %+v", got)
	}
	if got := AnalyzeQueryContext(ctx, query); len(got.Errors) == 0 || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("canceled analysis returned partial output: %+v", got)
	}

	limits := defaultParseLimits()
	limits.maxWork = 200
	if got := extractConditionsContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited extraction returned partial output: %+v", got)
	}
	if got := analyzeQueryContext(context.Background(), query, limits); !containsString(got.Errors, "parser limit exceeded: work budget") || len(got.Conditions) != 0 || got.ExpressionIncomplete {
		t.Fatalf("work-limited analysis returned partial output: %+v", got)
	}
}

// legacyOwnedBody selects an authored declaration owner, rather than flattening
// predicates across unrelated frames. The JSON boundary also exercises both
// extraction and semantic representations with the same ownership assertions.
func legacyOwnedBody(t *testing.T, value any, name string) *ParseResult {
	t.Helper()
	root := legacyParseResult(t, value)
	if root.BindingGraph == nil {
		t.Fatalf("missing binding graph for %s: %+v", name, root)
	}
	var id string
	for _, d := range root.BindingGraph.Declarations {
		if d.Name == name {
			if id != "" {
				t.Fatalf("ambiguous declaration %s", name)
			}
			id = d.ID
		}
	}
	var body *ParseResult
	for _, call := range root.BindingGraph.Invocations {
		if call.DeclarationID == id {
			if body != nil {
				t.Fatalf("multiple invocation owners for %s", name)
			}
			body = call.Body
		}
	}
	if id == "" || body == nil {
		t.Fatalf("missing body owner for %s: %+v", name, root.BindingGraph)
	}
	if body.BindingGraph != nil {
		t.Fatalf("body %s repeats outer graph", name)
	}
	return body
}

func legacyParseResult(t *testing.T, value any) *ParseResult {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var root ParseResult
	if err = json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	return &root
}

const legacyScopedBindingNote = "scoped binding predicates are owned by invocation body or argument results"

func legacyScopedWarnings(t *testing.T, value any, name string) []string {
	t.Helper()
	root := legacyParseResult(t, value)
	if !containsString(root.Warnings, legacyScopedBindingNote) {
		t.Fatalf("root missing binding ownership warning: %v", root.Warnings)
	}
	return legacyOwnedBody(t, value, name).Warnings
}
